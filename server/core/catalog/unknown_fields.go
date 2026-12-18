// Package catalog: unknown_fields.go — server-side form-input allowlist
// (design D52), the counterpart of required_fields.go's required guard. The
// governance intent of form cropping is "only expose some fields, everything
// else rides the defaults"; without a server-side allowlist a caller could
// submit values for variables the form never exposed and bypass that
// governance.
//
// Rule (lifecycle-api spec: 表单输入允许清单): a submitted form value key must
// either be declared in the form schema's `properties` or be a
// platform-merged `__upstream_*` stack-selection key. Anything else is
// reported so the caller can reject with SCHEMA_INVALID + invalid_argument,
// listing the offending fields. When the schema itself is unparseable the
// caller logs and skips the check (same behavior as MissingRequiredFields).
package catalog

import (
	"encoding/json"
	"sort"
	"strings"
)

// UnknownFormFields parses formSchemaJSON and returns the SORTED names of
// submitted values that are neither declared in the schema's properties nor
// `__upstream_*` platform keys. An unparseable schema returns an error so the
// caller can decide whether to skip or reject — it never guesses.
func UnknownFormFields(formSchemaJSON string, values map[string]string) ([]string, error) {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal([]byte(formSchemaJSON), &schema); err != nil {
		return nil, err
	}
	unknown := make([]string, 0, len(values))
	for name := range values {
		if _, declared := schema.Properties[name]; declared {
			continue
		}
		if strings.HasPrefix(name, "__upstream_") {
			continue
		}
		unknown = append(unknown, name)
	}
	// Map iteration order is random; sort so the client-facing message (and
	// tests) are deterministic.
	sort.Strings(unknown)
	return unknown, nil
}
