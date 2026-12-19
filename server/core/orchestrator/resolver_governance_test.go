// resolver_governance_test.go: pins the D28 S9 governance-tag contract
// (W13 B9) — catalog default_tags_json + managed-by reach the generated
// module ONLY when the module declares a `tags` variable.
package orchestrator

import (
	"encoding/json"
	"testing"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
)

func contractDeclaring(varNames ...string) *registry.Contract {
	c := &registry.Contract{}
	for _, n := range varNames {
		c.Variables = append(c.Variables, registry.ContractVariable{Name: n, Type: "map(string)"})
	}
	return c
}

func TestGovernanceTags(t *testing.T) {
	defaults := map[string]string{"team": "platform-ops", "cost-center": "cc-1"}

	t.Run("declared tags var receives merged platform tags", func(t *testing.T) {
		g := governanceTags(defaults, contractDeclaring("tags", "name"))
		tags, ok := g["tags"].(map[string]any)
		if !ok {
			t.Fatalf("governance.tags missing or wrong type: %#v", g)
		}
		if tags["team"] != "platform-ops" {
			t.Errorf("default tag lost: %#v", tags)
		}
		if tags["managed-by"] != "aether-platform" {
			t.Errorf("managed-by marker missing: %#v", tags)
		}
	})

	t.Run("module without tags var gets NO tags governance", func(t *testing.T) {
		if g := governanceTags(defaults, contractDeclaring("name", "cidr")); g != nil {
			t.Errorf("tags not declared — governance must be nil (unsupported argument risk), got %#v", g)
		}
	})

	t.Run("empty defaults still mark managed-by when declared", func(t *testing.T) {
		g := governanceTags(nil, contractDeclaring("tags"))
		tags := g["tags"].(map[string]any)
		if tags["managed-by"] != "aether-platform" {
			t.Errorf("managed-by marker missing: %#v", tags)
		}
		if len(tags) != 1 {
			t.Errorf("expected only managed-by, got %#v", tags)
		}
	})

	t.Run("governanceFromJSON rejects garbage", func(t *testing.T) {
		if g := governanceFromJSON([]byte(`not-json`), contractDeclaring("tags")); g != nil {
			t.Errorf("garbage JSON must yield nil, got %#v", g)
		}
		if g := governanceFromJSON([]byte(`{}`), contractDeclaring("tags")); g != nil {
			t.Errorf("empty JSON must yield nil, got %#v", g)
		}
		valid, _ := json.Marshal(map[string]string{"a": "b"})
		if g := governanceFromJSON(valid, contractDeclaring("tags")); g == nil {
			t.Error("valid tags JSON with declared var must produce governance")
		}
	})
}
