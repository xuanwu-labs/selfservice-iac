// runner_secretvars_test.go: pins the D51 runner contract (spec
// request-orchestration: 敏感值在执行期注入) — buildEnv appends
// TF_VAR_<name>=<plaintext> for every SecretVars entry on ALL three
// subprocess paths (plan / apply / destroy), and injects nothing when the
// request has no sealed secrets. Values flow ONLY into the env slice; they
// must not appear in argv.
package terramate

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunPlan_InjectsTFVarEnv(t *testing.T) {
	f := &envCaptureAdapter{}
	r := NewPlanApplyRunner(f, nil, "terraform")
	pctx := &PlanCtx{SecretVars: map[string]string{"password": "Fake-Plaintext-password"}}

	_, err := r.RunPlan(context.Background(), "/repo/global/rds-prod", pctx)
	require.NoError(t, err)
	require.NotEmpty(t, f.envs)
	for i, env := range f.envs {
		assert.Contains(t, env, "TF_VAR_password=Fake-Plaintext-password",
			"call #%d (%s) must carry the TF_VAR injection", i, strings.Join(f.args[i], " "))
	}
	// The plaintext travels ONLY via env — never as a command argument.
	for _, argv := range f.args {
		assert.NotContains(t, strings.Join(argv, " "), "Fake-Plaintext-password")
	}
}

func TestRunApply_InjectsTFVarEnv(t *testing.T) {
	f := &envCaptureAdapter{}
	r := NewPlanApplyRunner(f, nil, "terraform")

	_, err := r.RunApply(context.Background(), "/repo/global/rds-prod", "/repo/plan.tfplan",
		&PlanCtx{SecretVars: map[string]string{"password": "Fake-Plaintext-password"}})
	require.NoError(t, err)
	require.NotEmpty(t, f.envs)
	for _, env := range f.envs {
		assert.Contains(t, env, "TF_VAR_password=Fake-Plaintext-password")
	}
}

func TestRunDestroy_InjectsTFVarEnv(t *testing.T) {
	f := &envCaptureAdapter{}
	r := NewPlanApplyRunner(f, nil, "terraform")

	_, err := r.RunDestroy(context.Background(), "/repo/global/rds-prod",
		&PlanCtx{SecretVars: map[string]string{"password": "Fake-Plaintext-password"}})
	require.NoError(t, err)
	require.NotEmpty(t, f.envs)
	for _, env := range f.envs {
		assert.Contains(t, env, "TF_VAR_password=Fake-Plaintext-password")
	}
}

// No sealed secrets on the request → NO TF_VAR_* entry at all (spec scenario:
// 工单没有提供 password → 子进程环境不含 TF_VAR_password).
func TestBuildEnv_NoSecretsNoTFVar(t *testing.T) {
	f := &envCaptureAdapter{}
	r := NewPlanApplyRunner(f, nil, "terraform")

	_, err := r.RunApply(context.Background(), "/repo", "/repo/plan.tfplan", &PlanCtx{CloudAccountID: 0})
	require.NoError(t, err)
	for _, env := range f.envs {
		for _, kv := range env {
			assert.NotContains(t, kv, "TF_VAR_",
				"no SecretVars on the request → no TF_VAR_* env entry, got %q", kv)
		}
	}
}

// Multiple secret variables: every one gets its own TF_VAR_<name> entry.
func TestBuildEnv_MultipleSecretVarsSorted(t *testing.T) {
	f := &envCaptureAdapter{}
	r := NewPlanApplyRunner(f, nil, "terraform")

	env, err := r.buildEnv(context.Background(), &PlanCtx{SecretVars: map[string]string{
		"password": "Fake-Plaintext-password",
		"token":    "Fake-Plaintext-token",
	}})
	require.NoError(t, err)
	assert.Equal(t, []string{
		"TF_VAR_password=Fake-Plaintext-password",
		"TF_VAR_token=Fake-Plaintext-token",
	}, env, "TF_VAR entries must be deterministic (sorted by variable name)")
}
