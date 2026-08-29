// layers_json_test.go: pins D24 — the path template authority is the DB
// (layer_rule_set_versions.layers_json), parsed here so the resolver AND the
// stack recorder share ONE interpretation (W13 B10). The hardcoded
// LayerPathTemplate is only the no-DB fallback.
package pathgenerator

import "testing"

const seedLayersJSON = `[
  {"logical_id":"global","order":1,"path_template":"global/{{.component}}-{{.tenant}}-{{.env}}","depends_on":[]},
  {"logical_id":"middleware","order":2,"path_template":"middleware/{{.tenant}}/{{.component}}-{{.env}}","depends_on":["global"]},
  {"logical_id":"application","order":3,"path_template":"application/{{.tenant}}/{{.team}}/{{if .space}}{{.space}}/{{end}}{{.component}}-{{.env}}","depends_on":["global","middleware"]}
]`

func TestParseLayersJSON(t *testing.T) {
	templates := ParseLayersJSON([]byte(seedLayersJSON))

	if got := templates["global"]; got != "global/{{.component}}-{{.tenant}}-{{.env}}" {
		t.Errorf("global template = %q (tenant segment must be preserved — D29 tenant isolation)", got)
	}
	if got := templates["application"]; got == "" || got == LayerPathTemplate("application") {
		t.Errorf("application template must come from the DB, got %q", got)
	}
}

func TestParseLayersJSONGarbage(t *testing.T) {
	if got := ParseLayersJSON([]byte(`not json`)); len(got) != 0 {
		t.Errorf("garbage must yield empty map, got %v", got)
	}
	if got := ParseLayersJSON(nil); len(got) != 0 {
		t.Errorf("nil must yield empty map, got %v", got)
	}
	// entry without a template is skipped, not defaulted
	if got := ParseLayersJSON([]byte(`[{"logical_id":"x"}]`)); len(got) != 0 {
		t.Errorf("template-less entry must be skipped, got %v", got)
	}
}

// The DB template must actually RENDER through Generate — tenant lands in the
// path (two tenants, same component+env → distinct state keys).
func TestDBTemplateRendersTenantIsolation(t *testing.T) {
	templates := ParseLayersJSON([]byte(seedLayersJSON))
	pg := NewPathGenerator()

	a, err := pg.Generate(StackMeta{Layer: "global", Tenant: "corp-a", Component: "vpc", Env: "dev"}, templates["global"])
	if err != nil {
		t.Fatalf("render corp-a: %v", err)
	}
	b, err := pg.Generate(StackMeta{Layer: "global", Tenant: "corp-b", Component: "vpc", Env: "dev"}, templates["global"])
	if err != nil {
		t.Fatalf("render corp-b: %v", err)
	}
	if a.StateKey == b.StateKey {
		t.Errorf("tenant isolation broken: both tenants map to %q", a.StateKey)
	}
	if a.StateKey != "global/vpc-corp-a-dev" {
		t.Errorf("corp-a state key = %q, want global/vpc-corp-a-dev", a.StateKey)
	}
}
