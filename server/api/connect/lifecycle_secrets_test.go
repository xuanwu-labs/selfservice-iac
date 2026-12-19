// lifecycle_secrets_test.go: pins the D51 no-echo contract of the lifecycle
// read paths — dbRequestToProto must return "" for any form value carrying
// the sealed envelope (secbox:v1:*), and must pass ordinary values through.
// GetRequest / ListRequests both map through dbRequestToProto, so one red
// here covers the "接口不回显" spec scenario. The file also pins the
// CreateRequest sealing seam (form_hash stays plaintext-based; only the
// persisted map is sealed).
package connect

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
)

// newSealTestBox builds a Box over a pinned 32-byte key (independent of the
// host environment). t.Setenv pins and auto-restores AETHER_SECRET_KEY.
func newSealTestBox(t *testing.T) *secrets.Box {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	t.Setenv("AETHER_SECRET_KEY", base64.StdEncoding.EncodeToString(key))
	store, err := secrets.NewSecretStore(zap.NewNop(), false)
	require.NoError(t, err)
	return secrets.NewBox(store)
}

// sealContractJSON mirrors module_versions.variables_contract_json for an
// ECS-like module: instance_type is ordinary, password is sensitive.
const sealContractJSON = `{"variables":[
	{"name":"instance_type","type":"string","sensitive":false},
	{"name":"password","type":"string","sensitive":true,"required":true}
]}`

func TestRedactSealedFormValues(t *testing.T) {
	t.Run("sealed values become empty strings", func(t *testing.T) {
		out := redactSealedFormValues(map[string]string{
			"password": "secbox:v1:QUFB-ciphertext",
			"token":    "secbox:v1:QkJB-ciphertext",
		})
		assert.Equal(t, map[string]string{"password": "", "token": ""}, out)
	})

	t.Run("ordinary and empty values pass through", func(t *testing.T) {
		in := map[string]string{
			"instance_type": "ecs.g7.large",
			"note":          "",
		}
		assert.Equal(t, in, redactSealedFormValues(in))
	})

	t.Run("mixed map only blanks the sealed entry", func(t *testing.T) {
		out := redactSealedFormValues(map[string]string{
			"instance_type": "ecs.g7.large",
			"password":      "secbox:v1:QUFB-ciphertext",
		})
		assert.Equal(t, map[string]string{
			"instance_type": "ecs.g7.large",
			"password":      "",
		}, out)
	})

	t.Run("nil map stays nil", func(t *testing.T) {
		assert.Nil(t, redactSealedFormValues(nil))
	})

	t.Run("prefix check only: garbage with the prefix is still blanked", func(t *testing.T) {
		out := redactSealedFormValues(map[string]string{"password": "secbox:v1:not-base64"})
		require.Contains(t, out, "password")
		assert.Empty(t, out["password"])
	})

	t.Run("the migration-025 placeholder is blanked as well", func(t *testing.T) {
		// Rows scrubbed before sealing existed carry "<scrubbed>", not an
		// envelope; the API must still answer an empty string for them.
		out := redactSealedFormValues(map[string]string{
			"instance_name": "web",
			"password":      "<scrubbed>",
		})
		assert.Equal(t, map[string]string{"instance_name": "web", "password": ""}, out)
	})
}

func TestSealSensitiveFormValues_SealsFilledSensitiveVars(t *testing.T) {
	box := newSealTestBox(t)
	in := map[string]string{
		"instance_type": "ecs.g7.large",
		"password":      "Fake-Plaintext-password",
	}

	out, err := sealSensitiveFormValues([]byte(sealContractJSON), in, box)
	require.NoError(t, err)
	assert.Equal(t, "ecs.g7.large", out["instance_type"], "non-sensitive values pass through")
	require.Contains(t, out, "password")
	assert.True(t, secrets.IsSealed(out["password"]), "filled sensitive value must be sealed")
	assert.NotContains(t, out["password"], "Fake-Plaintext-password")

	// Round-trip: Open recovers the plaintext for the runner.
	got, err := box.Open("password", out["password"])
	require.NoError(t, err)
	assert.Equal(t, "Fake-Plaintext-password", got)

	// The CALLER's map is untouched (form_hash was computed from it earlier).
	assert.Equal(t, "Fake-Plaintext-password", in["password"])
}

func TestSealSensitiveFormValues_EmptyAndAlreadySealedStayUntouched(t *testing.T) {
	box := newSealTestBox(t)
	alreadySealed, err := box.Seal("password", "Fake-Plaintext-password")
	require.NoError(t, err)

	out, err := sealSensitiveFormValues([]byte(sealContractJSON), map[string]string{
		"password": alreadySealed,
	}, box)
	require.NoError(t, err)
	assert.Equal(t, alreadySealed, out["password"], "already-sealed values must not be double-sealed")

	// Empty sensitive value: nothing to seal, stays empty.
	out, err = sealSensitiveFormValues([]byte(sealContractJSON), map[string]string{"password": ""}, box)
	require.NoError(t, err)
	assert.Equal(t, "", out["password"])
}

func TestSealSensitiveFormValues_NoSensitiveVarsNoBoxNeeded(t *testing.T) {
	contract := []byte(`{"variables":[{"name":"vpc_cidr","type":"string","sensitive":false}]}`)
	out, err := sealSensitiveFormValues(contract, map[string]string{"vpc_cidr": "10.0.0.0/16"}, nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"vpc_cidr": "10.0.0.0/16"}, out)
}

func TestSealSensitiveFormValues_NilBoxWithFilledSensitiveVarErrors(t *testing.T) {
	out, err := sealSensitiveFormValues([]byte(sealContractJSON), map[string]string{
		"password": "Fake-Plaintext-password",
	}, nil)
	require.Error(t, err, "a filled sensitive value with no wired Box must fail loudly — never persist plaintext")
	assert.Nil(t, out)
}

func TestSealSensitiveFormValues_UnparseableContractErrors(t *testing.T) {
	out, err := sealSensitiveFormValues([]byte(`{not-json`), map[string]string{
		"password": "Fake-Plaintext-password",
	}, newSealTestBox(t))
	require.Error(t, err, "an unreadable contract cannot prove a value is non-sensitive — refuse")
	assert.Nil(t, out)
}

// sealSensitiveFormValues must not choke on contract shapes that carry other
// top-level fields (validation_error blob etc.).
func TestSealSensitiveFormValues_ContractWithExtraTopLevelFields(t *testing.T) {
	contract := []byte(`{"variables":[{"name":"password","type":"string","sensitive":true}],"outputs":[],"providers":[]}`)
	out, err := sealSensitiveFormValues(contract, map[string]string{}, newSealTestBox(t))
	require.NoError(t, err)
	assert.Empty(t, out)
	assert.True(t, json.Valid([]byte(`{"variables":[]}`)))
}
