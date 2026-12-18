// Package catalog: required_fields.go — server-side golden-form required
// guard (W29 B4), extracted from api/connect/lifecycle.go into this pure
// function so the rule is unit-testable without a DB (seam D).
//
// Rule (mirrors the frontend): every schema property must arrive non-empty
// UNLESS (a) it has a usable default (non-nil, non-empty-string — a boolean
// `false` default IS usable) or (b) its description marks it legitimately
// emptyable with "留空" / "为空" ("留空则由系统自动分配", "为空则归属默认资源组"
// — the provider treats "" as "use the cloud default").
package catalog

import (
	"encoding/json"
	"sort"
	"strings"
)

// MissingRequiredFields parses formSchemaJSON and returns the sorted names of
// properties whose form value is absent or empty although the property has no
// usable default and is not marked emptyable. An unparseable schema returns
// an error so the caller can decide whether to skip or reject.
func MissingRequiredFields(formSchemaJSON string, values map[string]string) ([]string, error) {
	var schema struct {
		Properties map[string]struct {
			Default     any    `json:"default"`
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(formSchemaJSON), &schema); err != nil {
		return nil, err
	}
	missing := make([]string, 0, len(schema.Properties))
	for name, prop := range schema.Properties {
		hasDefault := prop.Default != nil && prop.Default != ""
		emptyable := strings.Contains(prop.Description, "留空") || strings.Contains(prop.Description, "为空")
		v, ok := values[name]
		if !hasDefault && !emptyable && (!ok || v == "") {
			missing = append(missing, name)
		}
	}
	// Map iteration order is random; sort so the client-facing message (and
	// tests) are deterministic.
	sort.Strings(missing)
	return missing, nil
}
