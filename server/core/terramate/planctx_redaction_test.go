// planctx_redaction_test.go: pins the D51 logging redaction contract for
// PlanCtx. The struct carries SecretVars (variable name → UNSEALED plaintext,
// held only for the subprocess env), so every formatting path an operator can
// trigger — %v, %+v, %#v, JSON serialization, zap structured logging — MUST
// show at most the COUNT of secret variables, never a value.
package terramate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// redactPctx is the fixture: a PlanCtx as the resolver builds it, carrying
// two obviously-fake plaintexts.
func redactPctx() *PlanCtx {
	return &PlanCtx{
		CloudAccountID:           42,
		Region:                   "cn-hangzhou",
		ProviderEnvPrefix:        "ALICLOUD",
		StateBackendCredentialID: 7,
		SecretVars: map[string]string{
			"password": "Fake-Plaintext-password",
			"token":    "Fake-Plaintext-token",
		},
	}
}

func TestPlanCtx_FmtVerbsRedactSecretVars(t *testing.T) {
	p := redactPctx()
	for _, verb := range []string{"%v", "%+v", "%#v"} {
		verb := verb
		t.Run(verb, func(t *testing.T) {
			out := fmt.Sprintf(verb, p)
			assert.NotContains(t, out, "Fake-Plaintext-password", "verb %s must not leak SecretVars values", verb)
			assert.NotContains(t, out, "Fake-Plaintext-token")
			assert.Contains(t, out, "redacted", "verb %s must say the values are redacted", verb)
			// The variable NAMES are fine (they are schema identifiers).
			assert.Contains(t, out, "password")
		})
	}
}

func TestPlanCtx_JSONRedactsSecretVars(t *testing.T) {
	b, err := json.Marshal(redactPctx())
	require.NoError(t, err)
	out := string(b)
	assert.NotContains(t, out, "Fake-Plaintext-password")
	assert.NotContains(t, out, "Fake-Plaintext-token")
	assert.Contains(t, out, `"secret_vars_count":2`)
}

func TestPlanCtx_ZapLogRedactsSecretVars(t *testing.T) {
	var buf strings.Builder
	core := zapcore.NewCore(
		zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.AddSync(&buf),
		zapcore.DebugLevel,
	)
	logger := zap.New(core)
	logger.Info("planning", zap.Object("pctx", redactPctx()))

	out := buf.String()
	assert.NotContains(t, out, "Fake-Plaintext-password", "zap JSON output must not leak SecretVars values")
	assert.NotContains(t, out, "Fake-Plaintext-token")
	assert.Contains(t, out, `"secret_vars_count":2`)
}

func TestPlanCtx_EmptySecretVarsRedaction(t *testing.T) {
	p := &PlanCtx{CloudAccountID: 1}
	out := fmt.Sprintf("%v", p)
	assert.Contains(t, out, "redacted:0")
	b, err := json.Marshal(p)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"secret_vars_count":0`)
	assert.NotContains(t, string(b), "secret_vars\":{")
}

// Integration seam: buildEnv must map SecretVars into TF_VAR_* env entries —
// asserted here as a compile + behavior anchor for the runner slice.
func TestBuildEnv_InjectsTFVarSecrets(t *testing.T) {
	f := &envCaptureAdapter{}
	r := NewPlanApplyRunner(f, nil, "terraform")
	env, err := r.buildEnv(context.Background(), &PlanCtx{
		SecretVars: map[string]string{"password": "Fake-Plaintext-password"},
	})
	require.NoError(t, err)
	assert.Contains(t, env, "TF_VAR_password=Fake-Plaintext-password")
}

// envCaptureAdapter records the env slice of every invocation so tests can
// assert what the subprocess would have received.
type envCaptureAdapter struct {
	envs [][]string
	args [][]string
	n    int
}

func (f *envCaptureAdapter) Run(ctx context.Context, dir string, args []string) (RunResult, error) {
	return f.RunWithEnv(ctx, dir, args, nil)
}

func (f *envCaptureAdapter) RunWithEnv(_ context.Context, _ string, args []string, env []string) (RunResult, error) {
	f.args = append(f.args, args)
	f.envs = append(f.envs, env)
	f.n++
	return RunResult{ExitCode: 0}, nil
}

func (f *envCaptureAdapter) Version(_ context.Context) (string, error) { return "fake", nil }
