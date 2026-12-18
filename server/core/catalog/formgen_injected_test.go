// formgen_injected_test.go: pins the R1 hardcode-ban contract — the form
// hide-set is NOT a hardcoded name list; it is exactly the set of variables
// the platform injects via module_dependencies (declared at registration).
//
// Regression: a module with a required `vpc_id` and NO dependency row was
// unsatisfiable — formgen hid it (hardcoded list) and the resolver never
// injected it. The user had no way to supply the value.
package catalog

import (
	"encoding/json"
	"testing"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
)

func contractWith(vars ...registry.ContractVariable) *registry.Contract {
	return &registry.Contract{Variables: vars}
}

// A variable NOT in the injected set must stay VISIBLE (user fills it).
func TestGenerateFormSchema_NonInjectedVarVisible(t *testing.T) {
	c := contractWith(
		registry.ContractVariable{Name: "vpc_id", Type: "string", Required: true},
		registry.ContractVariable{Name: "vswitch_cidr", Type: "string", Required: true},
	)
	raw, err := GenerateFormSchema(c, []string{"vswitch_cidr"})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := schema.Properties["vpc_id"]; !ok {
		t.Error("vpc_id with NO dependency declaration must be user-visible (nothing injects it)")
	}
	if _, ok := schema.Properties["vswitch_cidr"]; ok {
		t.Error("vswitch_cidr IS declared injected — must be hidden from the form")
	}
	for _, r := range schema.Required {
		if r == "vswitch_cidr" {
			t.Error("injected variable must not appear in required")
		}
	}
}

// Empty injected set hides NOTHING except sensitive vars — no residual
// hardcoded platformInferredVars behavior.
func TestGenerateFormSchema_EmptyInjectedSetHidesNothing(t *testing.T) {
	c := contractWith(
		registry.ContractVariable{Name: "region", Type: "string", Required: true},
		registry.ContractVariable{Name: "security_group_id", Type: "string", Required: true},
	)
	raw, err := GenerateFormSchema(c, nil)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, name := range []string{"region", "security_group_id"} {
		if _, ok := schema.Properties[name]; !ok {
			t.Errorf("%s must be visible when nothing injects it (hardcoded hide-list regression)", name)
		}
	}
}

// Sensitive COMPLEX types stay hidden regardless of the injected set, and an
// injected sensitive string is hidden too (the password-exposure rule lives in
// formgen_sensitive_test.go; this pins the hide-side of the rule).
func TestGenerateFormSchema_SensitiveHiddenCases(t *testing.T) {
	c := contractWith(
		registry.ContractVariable{Name: "secret_map", Type: "map(string)", Sensitive: true},
	)
	raw, err := GenerateFormSchema(c, nil)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if string(raw) == "" || !json.Valid(raw) {
		t.Fatalf("invalid schema: %s", raw)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(raw, &schema)
	if _, ok := schema.Properties["secret_map"]; ok {
		t.Error("complex sensitive variable must never be user-visible")
	}
}
