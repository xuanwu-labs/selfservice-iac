// defaults_merge_test.go: pins the S1←S2 form-default backfill (W16).
//
// Industry practice (Backstage scaffolder / Spacelift / Terraform Cloud):
// the form a user sees is pre-filled with the EFFECTIVE baseline — the
// module's variables.tf defaults (S1, embedded in form_schema_json)
// overridden by the registrar's catalog defaults (S2, defaults_json). The
// user edits visible values, never starts from empty.
package catalog

import (
	"encoding/json"
	"testing"
)

func TestMergeDefaultsIntoSchema(t *testing.T) {
	schema := []byte(`{
		"type": "object",
		"required": ["vpc_cidr"],
		"properties": {
			"vpc_cidr": {"type": "string", "description": "CIDR"},
			"create": {"type": "boolean", "default": true},
			"vpc_description": {"type": "string", "default": "from module"}
		}
	}`)
	defaults := []byte(`{"vpc_description": "registrar override", "create": false}`)

	merged := MergeDefaultsIntoSchema(schema, defaults)

	var m struct {
		Properties map[string]struct {
			Default any `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(merged, &m); err != nil {
		t.Fatalf("unmarshal merged: %v", err)
	}

	// S2 overrides S1 on every key it sets.
	if m.Properties["vpc_description"].Default != "registrar override" {
		t.Errorf("S2 default must override S1, got %v", m.Properties["vpc_description"].Default)
	}
	if m.Properties["create"].Default != false {
		t.Errorf("S2 boolean override lost, got %v", m.Properties["create"].Default)
	}
	// Keys S2 does not set keep their S1 default (or none).
	if _, ok := m.Properties["vpc_cidr"].Default.(string); ok {
		t.Errorf("no-default property must stay default-less, got %v", m.Properties["vpc_cidr"].Default)
	}
}

func TestMergeDefaultsIntoSchemaDegenerate(t *testing.T) {
	schema := []byte(`{"properties":{"a":{"type":"string"}}}`)
	// empty / garbage defaults → schema unchanged (shape preserved)
	for _, d := range [][]byte{nil, []byte(`{}`), []byte(`not-json`)} {
		out := MergeDefaultsIntoSchema(schema, d)
		var m map[string]any
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatalf("output must stay valid JSON, defaults=%s: %v", d, err)
		}
		if _, ok := m["properties"]; !ok {
			t.Errorf("properties lost for defaults=%s", d)
		}
	}
	// garbage schema → returned as-is (caller handles)
	if got := MergeDefaultsIntoSchema([]byte(`nope`), []byte(`{"a":1}`)); string(got) != "nope" {
		t.Errorf("garbage schema must pass through, got %s", got)
	}
}
