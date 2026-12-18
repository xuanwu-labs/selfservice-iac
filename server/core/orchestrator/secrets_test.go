// secrets_test.go: pins the unseal seam between a stored request and the
// runner's PlanCtx (D51, spec request-orchestration 敏感值在执行期注入).
// Only SEALED values (secbox:v1:*) are unsealed into SecretVars; the
// migration-025 placeholder "<scrubbed>" and legacy plaintext leftovers are
// NOT ciphertext and are skipped. Unseal failures return an error that never
// carries the ciphertext (or its content).
package orchestrator

import (
	"encoding/base64"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
)

// newTestBox builds a Box over a fresh pinned key.
func newTestBox(t *testing.T) *secrets.Box {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	prev, hadPrev := os.LookupEnv("AETHER_SECRET_KEY")
	t.Setenv("AETHER_SECRET_KEY", base64.StdEncoding.EncodeToString(key))
	t.Cleanup(func() {
		if hadPrev {
			os.Setenv("AETHER_SECRET_KEY", prev)
		} else {
			os.Unsetenv("AETHER_SECRET_KEY")
		}
	})
	store, err := secrets.NewSecretStore(zap.NewNop(), false)
	require.NoError(t, err)
	return secrets.NewBox(store)
}

// ecsContract is the minimal ECS-like contract: password is sensitive.
var ecsContract = &registry.Contract{
	Variables: []registry.ContractVariable{
		{Name: "instance_type", Type: "string", Required: true},
		{Name: "password", Type: "string", Sensitive: true, Required: true},
	},
}

func TestUnsealSecretVars_SealedValueUnseals(t *testing.T) {
	box := newTestBox(t)
	sealed, err := box.Seal("password", "Fake-Plaintext-password")
	require.NoError(t, err)

	got, err := unsealSecretVars(ecsContract, map[string]any{"password": sealed}, box)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"password": "Fake-Plaintext-password"}, got)
}

func TestUnsealSecretVars_NonCiphertextsAreSkipped(t *testing.T) {
	box := newTestBox(t)
	formValues := map[string]any{
		"password":          "<scrubbed>", // migration-025 placeholder — not ciphertext
		"other":             "plain-value-not-sensitive",
		"empty":             "",
		"__upstream_vpc_id": "req-123",
	}
	got, err := unsealSecretVars(ecsContract, formValues, box)
	require.NoError(t, err)
	assert.Empty(t, got, "only IsSealed values are unsealed; scrubbed/legacy plaintext is skipped")
}

func TestUnsealSecretVars_MissingSensitiveVarOmitted(t *testing.T) {
	box := newTestBox(t)
	got, err := unsealSecretVars(ecsContract, map[string]any{"instance_type": "ecs.g7.large"}, box)
	require.NoError(t, err)
	assert.Empty(t, got, "a sensitive variable with no stored value is not injected")
}

func TestUnsealSecretVars_FailureDoesNotLeakCiphertext(t *testing.T) {
	box := newTestBox(t)
	sealed, err := box.Seal("password", "Fake-Plaintext-password")
	require.NoError(t, err)

	// Tamper with the ciphertext so GCM verification fails.
	raw, err := base64.StdEncoding.DecodeString(sealed[len(secrets.SealedPrefix):])
	require.NoError(t, err)
	raw[len(raw)-1] ^= 0xff
	tampered := secrets.SealedPrefix + base64.StdEncoding.EncodeToString(raw)

	got, err := unsealSecretVars(ecsContract, map[string]any{"password": tampered}, box)
	require.Error(t, err)
	assert.Empty(t, got)
	assert.NotContains(t, err.Error(), tampered, "the error must not echo the ciphertext")
	assert.NotContains(t, err.Error(), "Fake-Plaintext-password")
	assert.Contains(t, err.Error(), "password")
}

func TestUnsealSecretVars_NilBoxWithSealedValuesErrors(t *testing.T) {
	sealed, err := newTestBox(t).Seal("password", "Fake-Plaintext-password")
	require.NoError(t, err)

	got, err := unsealSecretVars(ecsContract, map[string]any{"password": sealed}, nil)
	require.Error(t, err, "a sealed value with no wired Box must fail loudly, never pass through")
	assert.Empty(t, got)
}

func TestUnsealSecretVars_NilContractOrEmptyValues(t *testing.T) {
	box := newTestBox(t)
	got, err := unsealSecretVars(nil, map[string]any{"password": "x"}, box)
	require.NoError(t, err)
	assert.Empty(t, got)

	got, err = unsealSecretVars(ecsContract, nil, box)
	require.NoError(t, err)
	assert.Empty(t, got)
}
