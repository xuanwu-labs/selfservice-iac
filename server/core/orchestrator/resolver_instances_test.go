// resolver_instances_test.go: pins the D25 map-cardinality wiring (W13 B8) —
// the resolver must carry the form's "instances" rows into CodegenInput so
// the generator can render a populated for_each.
package orchestrator

import "testing"

func TestInstancesFromForm(t *testing.T) {
	form := map[string]any{
		"instances": []any{
			map[string]any{"name": "web", "instance_type": "ecs.c6.large"},
			map[string]any{"name": "sidecar", "instance_type": "ecs.c6.large"},
		},
		"shared_tag": "team-a",
	}

	t.Run("map cardinality extracts rows", func(t *testing.T) {
		got := instancesFromForm("map", form)
		if len(got) != 2 {
			t.Fatalf("instances = %d rows, want 2", len(got))
		}
		if got[0]["name"] != "web" {
			t.Errorf("first instance key = %v, want web", got[0]["name"])
		}
	})

	t.Run("single cardinality yields nil", func(t *testing.T) {
		if got := instancesFromForm("single", form); got != nil {
			t.Errorf("single cardinality must not carry instances, got %v", got)
		}
	})

	t.Run("missing instances yields nil", func(t *testing.T) {
		if got := instancesFromForm("map", map[string]any{"other": 1}); got != nil {
			t.Errorf("no instances in form → nil, got %v", got)
		}
	})

	t.Run("non-map entries are skipped", func(t *testing.T) {
		got := instancesFromForm("map", map[string]any{
			"instances": []any{"not-a-map", map[string]any{"name": "ok"}},
		})
		if len(got) != 1 || got[0]["name"] != "ok" {
			t.Errorf("expected malformed entries skipped, got %v", got)
		}
	})
}
