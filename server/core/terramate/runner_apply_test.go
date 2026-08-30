// runner_apply_test.go: pins the D21 apply contract (apply the APPROVED saved
// plan) while tolerating the new-stack staleness edge (first plan persists the
// initial remote state, bumping the serial → "Saved plan is stale").
package terramate

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// fakeApplyAdapter records every invocation and replays scripted results.
type fakeApplyAdapter struct {
	calls    [][]string // argv per call
	results  []RunResult
	errs     []error
	n        int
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

// New-stack edge: the saved plan is stale (first plan bumped the remote state
// serial). RunApply MUST detect it and fall back to ONE atomic fresh
// plan+apply (-auto-approve, no plan file) instead of failing.
func TestRunApply_FallsBackToFreshApplyOnStalePlan(t *testing.T) {
	f := &fakeApplyAdapter{
		results: []RunResult{
			{ExitCode: 1, Stderr: "Error: Saved plan is stale\n\nThe given plan file can no longer be applied"},
		},
		errs: []error{fmt.Errorf("exit status 1")},
	}
	r := newApplyRunner(f)

	out, err := r.RunApply(context.Background(), "/repo/global/vswitch-dev", "/repo/plan.tfplan", nil)
	if err != nil {
		t.Fatalf("RunApply should recover from stale plan, got: %v", err)
	}
	if len(f.calls) != 2 {
		t.Fatalf("expected saved-plan attempt + fresh fallback (2 calls), got %d: %v", len(f.calls), f.calls)
	}
	second := strings.Join(f.calls[1], " ")
	if !strings.Contains(second, "-auto-approve") || strings.Contains(second, "/repo/plan.tfplan") {
		t.Errorf("fallback must be a fresh apply (auto-approve, no plan file), got: %q", second)
	}
	if out == nil {
		t.Fatal("expected ApplyOutput from the fallback run")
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
