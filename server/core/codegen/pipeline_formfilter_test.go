// pipeline_formfilter_test.go: pins the S8 parameter-pipeline contract —
// only variables the module contract DECLARES may enter resolved params.
//
// Regression (found by GUI E2E, W14): the RJSF form initializes from a
// fallback schema (name/notes) before the real form_schema_json arrives; the
// stale keys survived in the submitted form_values and rendered as
// `name = ""` / `notes = ""` — Unsupported argument, plan failed. The
// parameter pipeline is the last line of defense: unknown keys are dropped,
// never rendered.
package codegen_test

import (
	"context"
	"strings"
	"testing"

	"github.com/xuanwu-labs/selfservice-iac/server/core/codegen"
	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/core/stackmodel/pathgenerator"
)

func TestResolveParams_DropsUndeclaredFormKeys(t *testing.T) {
	contract := &registry.Contract{
		Variables: []registry.ContractVariable{
			{Name: "vpc_cidr", Type: "string", Required: true},
			{Name: "vpc_name", Type: "string"},
			{Name: "create", Type: "bool"},
		},
	}
	form := map[string]any{
		"vpc_cidr": "172.21.0.0/16",
		"vpc_name": "aether-ui-accept",
		// stale fallback-schema keys — must NOT survive
		"name":  "",
		"notes": "",
	}

	resolved := codegen.ResolveParams(contract, nil, form, nil, nil)

	if _, ok := resolved["name"]; ok {
		t.Error("undeclared form key 'name' leaked into resolved params (renders as Unsupported argument)")
	}
	if _, ok := resolved["notes"]; ok {
		t.Error("undeclared form key 'notes' leaked into resolved params")
	}
	if resolved["vpc_cidr"] != "172.21.0.0/16" {
		t.Errorf("declared key lost: %v", resolved["vpc_cidr"])
	}
	if resolved["vpc_name"] != "aether-ui-accept" {
		t.Errorf("declared key lost: %v", resolved["vpc_name"])
	}
}

// End-to-end through Generate: the rendered main.tf must not contain the
// stale keys even when they are present in form values.
func TestGenerate_UndeclaredFormKeysNotRendered(t *testing.T) {
	in := codegen.CodegenInput{
		Meta:          pathgenerator.StackMeta{Layer: "global", Tenant: "platform-default", Component: "vpc", Env: "dev"},
		PathTemplate:  "global/{{.component}}-{{.env}}",
		ComponentName: "vpc",
		ModuleSource:  "git::http://example/x.git//atomic/vpc?ref=abc",
		Contract: &registry.Contract{
			Variables: []registry.ContractVariable{
				{Name: "vpc_cidr", Type: "string", Required: true},
			},
		},
		FormValues: map[string]any{
			"vpc_cidr": "10.0.0.0/16",
			"name":     "",
			"notes":    "",
		},
	}
	g := codegen.NewGenerator(pathgenerator.NewPathGenerator())
	files, err := g.Generate(context.Background(), in)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	var mainTF []byte
	for path, content := range files {
		if strings.HasSuffix(path, "main.tf") {
			mainTF = content
		}
	}
	if mainTF == nil {
		t.Fatal("main.tf not generated")
	}
	if strings.Contains(string(mainTF), "name") || strings.Contains(string(mainTF), "notes") {
		t.Errorf("stale form keys rendered into main.tf:\n%s", mainTF)
	}
	if !strings.Contains(string(mainTF), "vpc_cidr") {
		t.Errorf("declared variable missing from main.tf:\n%s", mainTF)
	}
}
