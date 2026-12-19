// runner_apply_test.go: pins the D21 apply contract (apply the APPROVED saved
// plan) while tolerating the new-stack staleness edge (first plan persists the
// initial remote state, bumping the serial → "Saved plan is stale").
package terramate

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeApplyAdapter records every invocation and replays scripted results.
type fakeApplyAdapter struct {
	calls   [][]string // argv per call
	results []RunResult
	errs    []error
	n       int
}

func (f *fakeApplyAdapter) Run(ctx context.Context, dir string, args []string) (RunResult, error) {
	return f.RunWithEnv(ctx, dir, args, nil)
}

func (f *fakeApplyAdapter) RunWithEnv(_ context.Context, _ string, args []string, _ []string) (RunResult, error) {
	f.calls = append(f.calls, args)
	i := f.n
	f.n++
	if i < len(f.results) {
		return f.results[i], f.errs[i]
	}
	return RunResult{ExitCode: 0}, nil
}

func (f *fakeApplyAdapter) Version(_ context.Context) (string, error) { return "fake", nil }

func newApplyRunner(f *fakeApplyAdapter) *PlanApplyRunner {
	return NewPlanApplyRunner(f, nil, "terraform")
}

// D21: the default path MUST apply the exact approved plan artifact — the
// plan file path appears in argv and the invocation is NOT a fresh
// `-auto-approve` re-plan.
func TestRunApply_AppliesSavedPlanFirst(t *testing.T) {
	f := &fakeApplyAdapter{}
	r := newApplyRunner(f)

	out, err := r.RunApply(context.Background(), "/repo/global/vpc-dev", "/repo/plan.tfplan", nil)
	if err != nil {
		t.Fatalf("RunApply returned error: %v", err)
	}
	if out.ExitCode != 0 {
		t.Fatalf("unexpected exit code %d", out.ExitCode)
	}
	if len(f.calls) == 0 {
		t.Fatal("no invocation recorded")
	}
	argv := strings.Join(f.calls[0], " ")
	if !strings.Contains(argv, "/repo/plan.tfplan") {
		t.Errorf("apply did not use the saved plan: argv=%q", argv)
	}
	if strings.Contains(argv, "-auto-approve") && !strings.Contains(argv, "/repo/plan.tfplan") {
		t.Errorf("apply ran a fresh re-plan instead of the saved plan: argv=%q", argv)
	}
}

// D21: apply runs the approved plan and nothing else. A brand-new stack's
// saved plan is always stale by apply time — the plan itself wrote the
// initial state and bumped its serial — so a stale plan is re-planned, and the
// new plan is applied only when its changes are the approved ones. A missing
// plan is never replaced by a fresh one.
func TestRunApply_ApprovedPlanOnly(t *testing.T) {
	stale := RunResult{ExitCode: 1, Stderr: "Error: Saved plan is stale\n\nThe given plan file can no longer be applied"}
	approved := `{"resource_changes":[{"address":"alicloud_vpc.this","mode":"managed","change":{"actions":["create"],"after":{"cidr":"10.0.0.0/8"},"after_unknown":{"id":true}}}]}`
	otherValue := `{"resource_changes":[{"address":"alicloud_vpc.this","mode":"managed","change":{"actions":["create"],"after":{"cidr":"172.16.0.0/12"},"after_unknown":{"id":true}}}]}`
	otherAction := `{"resource_changes":[{"address":"alicloud_vpc.this","mode":"managed","change":{"actions":["update"],"after":{"cidr":"10.0.0.0/8"},"after_unknown":{}}}]}`
	exit1 := fmt.Errorf("exit status 1")

	tests := []struct {
		name          string
		planFile      string
		results       []RunResult
		errs          []error
		wantErr       error
		wantCalls     int
		wantApplies   int
		wantLast      string // fragment the last invocation must contain
		wantReplanned bool
	}{
		{
			name:      "no stored plan",
			planFile:  "",
			wantErr:   ErrPlanMissing,
			wantCalls: 0,
		},
		{
			name:          "stale plan, same changes",
			planFile:      "/repo/plan.tfplan",
			results:       []RunResult{stale, {ExitCode: 0, Stdout: approved}, {ExitCode: 2}, {ExitCode: 0, Stdout: approved}, {ExitCode: 0}},
			errs:          []error{exit1, nil, nil, nil, nil},
			wantCalls:     5,
			wantApplies:   2,
			wantLast:      "/repo/plan.tfplan.replan",
			wantReplanned: true,
		},
		{
			name:      "stale plan, different values",
			planFile:  "/repo/plan.tfplan",
			results:   []RunResult{stale, {ExitCode: 0, Stdout: approved}, {ExitCode: 2}, {ExitCode: 0, Stdout: otherValue}},
			errs:      []error{exit1, nil, nil, nil},
			wantErr:   ErrPlanDrifted,
			wantCalls: 4, wantApplies: 1,
		},
		{
			name:      "stale plan, different action",
			planFile:  "/repo/plan.tfplan",
			results:   []RunResult{stale, {ExitCode: 0, Stdout: approved}, {ExitCode: 2}, {ExitCode: 0, Stdout: otherAction}},
			errs:      []error{exit1, nil, nil, nil},
			wantErr:   ErrPlanDrifted,
			wantCalls: 4, wantApplies: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeApplyAdapter{results: tt.results, errs: tt.errs}
			r := newApplyRunner(f)

			out, err := r.RunApply(context.Background(), "/repo/global/vpc-dev", tt.planFile, nil)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				require.NotNil(t, out)
				assert.Equal(t, tt.wantReplanned, out.Replanned, "Replanned")
			}
			require.Len(t, f.calls, tt.wantCalls, "invocations: %v", f.calls)
			applies := 0
			for i, call := range f.calls {
				argv := strings.Join(call, " ")
				assert.NotContains(t, argv, "-auto-approve", "call %d must not plan and apply in one unapproved step", i)
				if strings.Contains(argv, " apply ") {
					applies++
				}
			}
			assert.Equal(t, tt.wantApplies, applies, "terraform apply invocations")
			if tt.wantLast != "" {
				last := strings.Join(f.calls[len(f.calls)-1], " ")
				assert.Contains(t, last, " apply ")
				assert.Contains(t, last, tt.wantLast)
			}
		})
	}
}

// Any other apply failure MUST propagate — no silent masking behind the
// stale-fallback path.
func TestRunApply_PropagatesNonStaleErrors(t *testing.T) {
	f := &fakeApplyAdapter{
		results: []RunResult{
			{ExitCode: 1, Stderr: "Error: creating ECS instance: Zone.NotOnSale"},
		},
		errs: []error{fmt.Errorf("exit status 1")},
	}
	r := newApplyRunner(f)

	out, err := r.RunApply(context.Background(), "/repo", "/repo/plan.tfplan", nil)
	if err == nil {
		t.Fatal("expected error for non-stale apply failure")
	}
	if out == nil || out.ExitCode != 1 {
		t.Fatalf("expected failed ApplyOutput, got %+v", out)
	}
	if len(f.calls) != 1 {
		t.Errorf("non-stale failure must not trigger fallback, got %d calls", len(f.calls))
	}
	if !strings.Contains(err.Error(), "Zone.NotOnSale") {
		t.Errorf("error must surface the terraform cause, got: %v", err)
	}
}

// W17: DestroyStack runs terraform destroy in the stack dir with the same
// credential injection as apply.
func TestRunDestroy_ArgvAndEnv(t *testing.T) {
	f := &fakeApplyAdapter{}
	r := NewPlanApplyRunner(f, nil, "terraform")

	out, err := r.RunDestroy(context.Background(), "/repo/global/vpc-dev", nil)
	if err != nil {
		t.Fatalf("RunDestroy: %v", err)
	}
	if out == nil {
		t.Fatal("expected ApplyOutput")
	}
	if len(f.calls) < 2 {
		t.Fatalf("expected init + destroy invocations, got %d", len(f.calls))
	}
	first := strings.Join(f.calls[0], " ")
	if !strings.Contains(first, "init") {
		t.Errorf("fresh worktree must init first, got %q", first)
	}
	argv := strings.Join(f.calls[1], " ")
	if !strings.Contains(argv, "destroy") || !strings.Contains(argv, "-auto-approve") {
		t.Errorf("expected `terraform destroy -auto-approve`, got %q", argv)
	}
}

func TestRunDestroy_PropagatesFailure(t *testing.T) {
	f := &fakeApplyAdapter{
		results: []RunResult{{ExitCode: 0}, {ExitCode: 1, Stderr: "Error: deleting VPC: DependencyViolation"}},
		errs:    []error{nil, fmt.Errorf("exit status 1")},
	}
	r := NewPlanApplyRunner(f, nil, "terraform")
	out, err := r.RunDestroy(context.Background(), "/repo", nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "DependencyViolation") {
		t.Errorf("error must surface the cause, got %v", err)
	}
	if out.ExitCode != 1 {
		t.Errorf("expected failed output, got %+v", out)
	}
}
