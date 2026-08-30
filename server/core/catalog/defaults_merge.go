// Package catalog: defaults_merge.go — S1←S2 form-default backfill (W16).
//
// The request form must pre-fill with the EFFECTIVE baseline (industry
// practice: Backstage scaffolder, Spacelift stack config, Terraform Cloud
// workspace variables): the module's variables.tf defaults (S1, already
// embedded as properties[].default in form_schema_json) overridden by the
// registrar's catalog defaults (S2, defaults_json). The frontend renders
// whatever the backend returns — it stores nothing.
package catalog

import "encoding/json"

// MergeDefaultsIntoSchema overlays defaultsJSON (S2, {key: value}) onto the
// properties[].default of schemaJSON (S1). Keys absent from defaults keep
// their S1 default; keys S2 sets win verbatim. Degenerate inputs pass the
// schema through unchanged (still valid JSON).
func MergeDefaultsIntoSchema(schemaJSON, defaultsJSON []byte) []byte {
	var schema map[string]json.RawMessage
	if err := json.Unmarshal(schemaJSON, &schema); err != nil {
		return schemaJSON
	}
	var props map[string]map[string]any
	if raw, ok := schema["properties"]; ok {
		if err := json.Unmarshal(raw, &props); err != nil || props == nil {
			return schemaJSON
		}
	} else {
		return schemaJSON
	}

	var defaults map[string]any
	if len(defaultsJSON) > 0 {
		if err := json.Unmarshal(defaultsJSON, &defaults); err != nil || defaults == nil {
			defaults = nil
		}
	}
	if len(defaults) > 0 {
		for key, val := range defaults {
			prop, ok := props[key]
			if !ok {
				// Default for a variable the module doesn't declare — drop
				// (ApplyDefaults already enforces this; keep the merge
				// defensive and consistent).
				continue
			}
			if prop == nil {
				prop = map[string]any{}
			}
			prop["default"] = val
			props[key] = prop
		}
	}

	// Re-encode properties then the whole document, preserving other keys.
	propsRaw, err := json.Marshal(props)
	if err != nil {
		return schemaJSON
	}
	schema["properties"] = propsRaw
	out, err := json.Marshal(schema)
	if err != nil {
		return schemaJSON
	}
	return out
}
