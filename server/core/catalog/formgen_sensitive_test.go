// formgen_sensitive_test.go: pins the D51 form-cropping rule for SENSITIVE
// variables. Before step 2, formgen hid every sensitive variable (Rule 1), so
// users could never fill a password and the platform had nothing to seal.
// The rule is now: a sensitive variable exposed ONLY when it is a scalar
// string AND not platform-injected (module_dependencies) — rendered as a
// password field ({type, writeOnly, ui:widget:password}) with NO default, so
// the value always arrives fresh from the user and is sealed at CreateRequest.
package catalog

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
)

// formSchema is the decoded shape the assertions need.
type formSchema struct {
	Properties map[string]map[string]any `json:"properties"`
	Required   []string                  `json:"required"`
}

func generateSchema(t *testing.T, c *registry.Contract, injected []string) formSchema {
	t.Helper()
	raw, err := GenerateFormSchema(c, injected)
	require.NoError(t, err)
	var s formSchema
	require.NoError(t, json.Unmarshal(raw, &s))
	return s
}

func TestGenerateFormSchema_RequiredSensitiveStringIsPasswordField(t *testing.T) {
	s := generateSchema(t, contractWith(
		registry.ContractVariable{Name: "password", Type: "string", Required: true, Sensitive: true,
			Description: "ECS 登录密码"},
		registry.ContractVariable{Name: "instance_type", Type: "string", Required: true},
	), nil)

	prop, ok := s.Properties["password"]
	require.True(t, ok, "required sensitive string MUST be exposed so the user can fill it")
	assert.Equal(t, "string", prop["type"])
	assert.Equal(t, true, prop["writeOnly"])
	assert.Equal(t, "password", prop["ui:widget"])
	assert.Equal(t, "ECS 登录密码", prop["description"])
	assert.NotContains(t, prop, "default", "password fields must never carry a default")
	assert.Contains(t, s.Required, "password")

	// The ordinary field is untouched.
	assert.NotContains(t, s.Properties["instance_type"], "ui:widget")
}

func TestGenerateFormSchema_OptionalSensitiveStringHasNoDefault(t *testing.T) {
	// A sensitive variable with a contract default (e.g. password = "") is
	// still exposed WITHOUT the default: the user fills it or leaves it empty.
	s := generateSchema(t, contractWith(
		registry.ContractVariable{Name: "password", Type: "string", Sensitive: true, Default: ""},
	), nil)

	prop, ok := s.Properties["password"]
	require.True(t, ok, "optional sensitive string must still be user-fillable")
	assert.Equal(t, "password", prop["ui:widget"])
	assert.NotContains(t, s.Required, "password")
}

func TestGenerateFormSchema_SensitiveComplexTypeStaysHidden(t *testing.T) {
	s := generateSchema(t, contractWith(
		registry.ContractVariable{Name: "secret_map", Type: "map(string)", Sensitive: true, Required: true},
		registry.ContractVariable{Name: "secret_list", Type: "list(string)", Sensitive: true},
	), nil)
	assert.NotContains(t, s.Properties, "secret_map", "complex sensitive vars cannot be a password input")
	assert.NotContains(t, s.Properties, "secret_list")
}

func TestGenerateFormSchema_InjectedSensitiveVarStaysHidden(t *testing.T) {
	// Rule 2 still wins: a platform-injected variable is never user-facing,
	// even when it is a sensitive string.
	s := generateSchema(t, contractWith(
		registry.ContractVariable{Name: "private_key", Type: "string", Required: true, Sensitive: true},
	), []string{"private_key"})
	assert.NotContains(t, s.Properties, "private_key")
	assert.NotContains(t, s.Required, "private_key")
}
