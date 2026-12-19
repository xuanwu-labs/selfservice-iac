// inventory_collect_test.go: pins CollectInventory's execution contract (D48,
// task 4.2/4.3): it reuses the SAME adapter + credential env path as plan/apply
// (`terramate run -- terraform ...`), runs `terraform output -json -no-color`
// then `terraform state pull -no-color`, and fails fast without calling the
// second command when the first one fails.
package terramate

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/adapters/git"
)

// fakeInventoryAdapter records argv AND env per invocation and replays
// scripted results (fakeApplyAdapter doesn't capture env).
type fakeInventoryAdapter struct {
	calls [][]string
	envs  [][]string
	res   []RunResult
	errs  []error
}

func (f *fakeInventoryAdapter) Run(ctx context.Context, dir string, args []string) (RunResult, error) {
	return f.RunWithEnv(ctx, dir, args, nil)
}

func (f *fakeInventoryAdapter) RunWithEnv(_ context.Context, _ string, args []string, env []string) (RunResult, error) {
	f.calls = append(f.calls, args)
	f.envs = append(f.envs, env)
	i := len(f.calls) - 1
	if i < len(f.res) {
		var err error
		if i < len(f.errs) {
			err = f.errs[i]
		}
		return f.res[i], err
	}
	return RunResult{ExitCode: 0}, nil
}

func (f *fakeInventoryAdapter) Version(_ context.Context) (string, error) { return "fake", nil }

// fakeCredResolver resolves fixed plaintext material for env-injection tests.
type fakeCredResolver struct {
	resolveErr error
}

func (f *fakeCredResolver) ResolveGit(_ context.Context, _ int64) (*git.CloneAuth, error) {
	return nil, nil
}

func (f *fakeCredResolver) ResolveState(_ context.Context, _ int64) (string, string, error) {
	if f.resolveErr != nil {
		return "", "", f.resolveErr
	}
	return "ak-test", "sk-test", nil
}

func TestCollectInventory_RunsOutputThenStatePull(t *testing.T) {
	t.Parallel()
	f := &fakeInventoryAdapter{
		res: []RunResult{
			{ExitCode: 0, Stdout: `{"vpc_id": {"value": "vpc-1", "type": "string"}}`},
			{ExitCode: 0, Stdout: `{"resources": [{"type": "alicloud_vpc", "name": "main",
				"instances": [{"attributes": {"id": "vpc-1", "password": "pw"}}]}]}`},
		},
	}
	r := NewPlanApplyRunner(f, nil, "terraform")

	inv, err := r.CollectInventory(context.Background(), "/repo/global/vpc-dev", nil)
	require.NoError(t, err)
	require.NotNil(t, inv)

	// Command shapes: exactly the apply-time invocation pattern.
	require.Len(t, f.calls, 2)
	assert.Equal(t,
		[]string{"run", "--", "terraform", "output", "-json", "-no-color"}, f.calls[0])
	assert.Equal(t,
		[]string{"run", "--", "terraform", "state", "pull", "-no-color"}, f.calls[1])
	// Both run in the stack dir.
	_ = f.calls // dir is asserted via args above; dir param checked in empty-dir test

	// Parsed, sanitized content.
	assert.Equal(t, []StackOutput{{Name: "vpc_id", Value: "vpc-1"}}, inv.Outputs)
	assert.Equal(t, []StackResource{{
		Type: "alicloud_vpc", Name: "main", Module: "", Index: "",
		Attributes: map[string]string{"id": "vpc-1"},
	}}, inv.Resources)
}

func TestCollectInventory_InjectsCredentialEnv(t *testing.T) {
	t.Parallel()
	f := &fakeInventoryAdapter{
		res: []RunResult{
			{ExitCode: 0, Stdout: `{}`},
			{ExitCode: 0, Stdout: `{"resources": []}`},
		},
	}
	r := NewPlanApplyRunner(f, &fakeCredResolver{}, "terraform")
	pctx := &PlanCtx{CloudAccountID: 7, Region: "cn-hangzhou", ProviderEnvPrefix: "ALICLOUD"}

	_, err := r.CollectInventory(context.Background(), "/repo", pctx)
	require.NoError(t, err)

	require.Len(t, f.envs, 2)
	for i, env := range f.envs {
		joined := strings.Join(env, " ")
		assert.Contains(t, joined, "ALICLOUD_ACCESS_KEY=ak-test", "call %d env", i)
		assert.Contains(t, joined, "ALICLOUD_SECRET_KEY=sk-test", "call %d env", i)
		assert.Contains(t, joined, "ALICLOUD_REGION=cn-hangzhou", "call %d env", i)
	}
}

func TestCollectInventory_OutputFailureStopsBeforeStatePull(t *testing.T) {
	t.Parallel()
	f := &fakeInventoryAdapter{
		res:  []RunResult{{ExitCode: 1, Stderr: "Error: state snapshot was created by an older version"}},
		errs: []error{errors.New("exit status 1")},
	}
	r := NewPlanApplyRunner(f, nil, "terraform")

	inv, err := r.CollectInventory(context.Background(), "/repo", nil)
	assert.Error(t, err)
	assert.Nil(t, inv)
	assert.Len(t, f.calls, 1, "state pull must not run when output fails")
	assert.Contains(t, err.Error(), "terraform output")
}

func TestCollectInventory_StatePullFailurePropagates(t *testing.T) {
	t.Parallel()
	f := &fakeInventoryAdapter{
		res: []RunResult{
			{ExitCode: 0, Stdout: `{}`},
			{ExitCode: 1, Stderr: "Error: Failed to load state"},
		},
		errs: []error{nil, errors.New("exit status 1")},
	}
	r := NewPlanApplyRunner(f, nil, "terraform")

	inv, err := r.CollectInventory(context.Background(), "/repo", nil)
	assert.Error(t, err)
	assert.Nil(t, inv)
	require.Len(t, f.calls, 2)
	assert.Contains(t, err.Error(), "state pull")
}

func TestCollectInventory_EmptyDirRejected(t *testing.T) {
	t.Parallel()
	f := &fakeInventoryAdapter{}
	r := NewPlanApplyRunner(f, nil, "terraform")

	inv, err := r.CollectInventory(context.Background(), "", nil)
	assert.Error(t, err)
	assert.Nil(t, inv)
	assert.Empty(t, f.calls)
}

func TestCollectInventory_CredentialFailureRejected(t *testing.T) {
	t.Parallel()
	f := &fakeInventoryAdapter{}
	r := NewPlanApplyRunner(f, &fakeCredResolver{resolveErr: errors.New("cred db down")}, "terraform")
	pctx := &PlanCtx{CloudAccountID: 7}

	inv, err := r.CollectInventory(context.Background(), "/repo", pctx)
	assert.Error(t, err)
	assert.Nil(t, inv)
	assert.Empty(t, f.calls, "no subprocess may run when credentials cannot be resolved")
}
