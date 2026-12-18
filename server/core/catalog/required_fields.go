// Package catalog: required_fields.go — server-side form required guard,
// extracted from api/connect/lifecycle.go into this pure function so the rule
// is unit-testable without a DB (seam D).
//
// Rule (the same one the frontend applies): a form value is mandatory exactly
// when the form schema lists it in `required`. `required` is derived from the
// module contract when the catalog item is published (GenerateFormSchema: a
// variable without a default), so the schema is the single source. Defaults
// and description wording play no part: inferring "mandatory" from an
// empty-string default made every optional string field mandatory unless its
// description happened to contain a keyword.
package catalog

import (
	"encoding/json"
	"sort"
)

// MissingRequiredFields parses formSchemaJSON and returns the sorted names
// listed in `required` whose form value is absent or empty. A missing or null
// `required` array means nothing is mandatory. An unparseable schema returns
// an error so the caller can decide whether to skip or reject.
func MissingRequiredFields(formSchemaJSON string, values map[string]string) ([]string, error) {
	var schema struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal([]byte(formSchemaJSON), &schema); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(schema.Required))
	missing := make([]string, 0, len(schema.Required))
	for _, name := range schema.Required {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		if values[name] == "" {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	return missing, nil
}
