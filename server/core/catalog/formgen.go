// Package catalog: formgen.go — generates a user-facing form JSON Schema
// (catalog_items.form_schema_json) from a registry.Contract (W1-03 D3).
//
// The contract captures every scalar variable of a module. The form schema
// crops that down to ONLY what an end user (requester) should see:
// platform-injected identifiers are hidden, sensitive scalar strings are
// exposed as password fields (no default; D51 — CreateRequest seals them),
// required fields are surfaced (and enforced via the `required` array), and
// optional fields with a scalar default are exposed as pre-filled defaults
// the user can override.
//
// The output is a Draft 2020-12 JSON Schema document; it is re-checked at
// publish time by the D40 Validator (validator.go) before being persisted.

package catalog

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
)

// platformInferredVars (hardcoded hide-list) was REMOVED in W13 R1: the
// hide-set now comes from module_dependencies (the declared injection
// contract), passed to GenerateFormSchema as injectedVars. See
// formgen_injected_test.go for the pinned behavior.

// GenerateFormSchema crops a module contract down to the user-visible form
// schema (W1-03 D3). It is a free function: no state is needed and the result
// is a pure function of the input contract + injected set, which makes it
// trivially testable.
//
// injectedVars is the set of variable names the platform injects at request
// resolution time — derived from module_dependencies (declared at
// registration, W13 R1). It REPLACES the old hardcoded platformInferredVars
// name list: a variable the platform does NOT inject must be user-fillable,
// otherwise a module with e.g. a required vpc_id and no dependency row would
// be unsatisfiable (hidden from the form AND never injected).
//
// Cropping rules (applied in order, first match wins):
//  1. HIDE if in injectedVars  — platform-injected via module_dependencies
//     (wins over everything, sensitive included: an injected secret is never
//     user-facing).
//  2. SENSITIVE (D51): a sensitive variable is user-FILLABLE only as a
//     password field, only when it is a scalar string: property carries
//     {"type":"string","writeOnly":true,"ui:widget":"password"} and NO
//     default (the value must arrive fresh from the user; CreateRequest seals
//     it before persisting). Required sensitive strings join `required`.
//     Sensitive variables of any other (complex) type are HIDDEN — they
//     cannot render as a password input and must not leak as literals.
//  3. EXPOSE if Required=true  — added to `properties` AND `required`.
//  4. EXPOSE if Required=false with a scalar Default — added to `properties`
//     with that `default` (user may override).
//  5. SKIP otherwise (complex/optional with no scalar default).
//
// Returns a Draft 2020-12 schema document of shape:
//
//	{ "type": "object", "properties": { ... }, "required": [ ... ] }
//
// `properties` and `required` are always present (possibly empty) so the
// document is a legal object schema even when nothing is user-visible.
func GenerateFormSchema(contract *registry.Contract, injectedVars []string) (json.RawMessage, error) {
	if contract == nil {
		return nil, fmt.Errorf("formgen: contract is nil")
	}
	injected := make(map[string]struct{}, len(injectedVars))
	for _, v := range injectedVars {
		injected[strings.ToLower(strings.TrimSpace(v))] = struct{}{}
	}

	properties := make(map[string]map[string]any)
	var required []string

	for _, v := range contract.Variables {
		// Rule 1: platform-injected identifiers (module_dependencies) —
		// never user-facing, sensitive or not.
		if _, ok := injected[strings.ToLower(strings.TrimSpace(v.Name))]; ok {
			continue
		}

		// Rule 2 (D51): sensitive variables. Expose scalar strings as
		// password fields (no default — secrets must be freshly entered);
		// hide everything else.
		if v.Sensitive {
			if strings.TrimSpace(v.Type) != "string" {
				continue
			}
			prop := map[string]any{
				"type":      "string",
				"writeOnly": true,
				"ui:widget": "password",
			}
			if v.Description != "" {
				prop["description"] = v.Description
			}
			properties[v.Name] = prop
			if v.Required {
				required = append(required, v.Name)
			}
			continue
		}

		jsonType, ok := tfTypeToJSONSchema(v.Type)
		// Rule 5 (partial): complex types we can't represent scalars for are
		// skipped, UNLESS the variable is required — a required complex var is
		// still surfaced as an opaque object so the user must supply it.
		if !ok && !v.Required {
			continue
		}

		prop := map[string]any{"type": jsonType}
		if v.Description != "" {
			prop["description"] = v.Description
		}

		// Rule 3 vs Rule 4.
		if v.Required {
			prop["type"] = jsonType // may be "object" fallback for required-complex
			properties[v.Name] = prop
			required = append(required, v.Name)
			continue
		}

		// Optional: only expose when a scalar default exists.
		if !isScalar(v.Default) {
			continue
		}
		prop["default"] = v.Default
		properties[v.Name] = prop
	}

	schema := map[string]any{
		"type":       "object",
		"properties": properties,
	}
	// Ensure required is never nil — JSON marshals nil []string as null, but
	// JSON Schema Draft 2020-12 requires an array (even empty). Initialize to
	// []string{} when no user-visible required fields exist.
	if len(required) > 0 {
		schema["required"] = required
	} else {
		schema["required"] = []string{}
	}

	buf, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("formgen: marshal form schema: %w", err)
	}
	return buf, nil
}

// tfTypeToJSONSchema maps a Terraform type expression to a JSON Schema 2020-12
// type keyword. Returns (type, true) for scalar types we can surface; for
// anything complex (list/map/object/tuple/set/any) it returns ("object", false)
// to let the caller decide whether to still include the variable.
//
// Terraform types come from tfconfig as Go strings (after the cty → string
// normalization in terraform-config-inspect). They may be:
//   - "string", "number", "bool"           (simple)
//   - "list(...)", "set(...)", "tuple(...)" (collections)
//   - "map(...)", "object(...)"             (collections)
//   - "any"                                 (dynamic)
//
// number maps to "integer" when the default is an integer-shaped value and to
// "number" otherwise; here we default to "number" (the more permissive type)
// and rely on the caller's default value to carry the actual shape. This keeps
// the mapping a pure function of the type string.
func tfTypeToJSONSchema(tfType string) (string, bool) {
	switch strings.TrimSpace(tfType) {
	case "string":
		return "string", true
	case "number":
		return "number", true
	case "bool":
		return "boolean", true
	default:
		// list/set/map/object/tuple/any/empty — complex or unknown.
		return "object", false
	}
}

// isScalar reports whether v is a scalar the contract/JSON round-trips cleanly:
// string, bool, or a JSON number (int/float). Mirrors the scalarDefault rule
// in the registry extractor (D25): complex defaults are not encoded.
func isScalar(v any) bool {
	switch v.(type) {
	case string, bool, int, int32, int64, float32, float64:
		return true
	default:
		return false
	}
}
