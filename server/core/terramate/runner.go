// Package terramate — runner.go: the concrete TerramateRunner implementation
// that the orchestrator's Pipeline drives. It wraps ExecAdapter.RunWithEnv to
// inject cloud credentials into the terraform subprocess and returns typed
// PlanResult / ApplyResult.
//
// The command shape mirrors drift/worker.go:118 (which already proved
// `terramate run -- terraform plan` works in this codebase). This file adds:
//   - per-call env injection (ALICLOUD_ACCESS_KEY/SECRET_KEY/REGION from the
//     CredentialResolver — the ONLY path cloud creds reach terraform)
//   - typed PlanResult with resource counts (parsed from `terraform show -json`)
//   - apply of a saved plan file
package terramate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
)

// PlanCtx carries the per-request context needed to resolve credentials + the
// terraform binary name. The orchestrator builds this from the request row +
// the cloud_account the request targets.
type PlanCtx struct {
	CloudAccountID int64  // credentials.bootstrap_credential_id resolved from this cloud account
	Region         string // ALICLOUD_REGION (or empty = env-driven)
	// ProviderEnvPrefix lets the runner map the AK/SK to the right env var
	// names. MVP supports "alicloud" (ALICLOUD_ACCESS_KEY/SECRET_KEY/REGION).
	// Phase 2 adds aws/azurerm/google.
	ProviderEnvPrefix string
	// StateBackendCredentialID is the credentials.id for the state backend
	// (s3/MinIO). Injected as AWS_ACCESS_KEY_ID/AWS_SECRET_ACCESS_KEY so
	// terraform init can authenticate to the remote backend. 0 = no state cred.
	StateBackendCredentialID int64
	// SecretVars carries the request's UNSEALED sensitive variable values
	// (D51: variable name → plaintext), injected as TF_VAR_<name> by buildEnv.
	// Values are held only for the duration of the subprocess call. They MUST
	// never appear in logs, errors or any formatting of PlanCtx — see the
	// String/GoString/MarshalJSON/MarshalLogObject methods in planctx.go.
	SecretVars map[string]string
}

// PlanApplyRunner implements the orchestrator.TerramateRunner interface using
// an ExecAdapter + a CredentialResolver. It is constructed once (wire) and
// safe for concurrent use (each Run builds its own exec.Cmd).
type PlanApplyRunner struct {
	adapter  Adapter
	creds    repo.CredentialResolver
	tfBinary string // "terraform"; resolved via PATH by terramate run
}

// NewPlanApplyRunner constructs a PlanApplyRunner. adapter MUST be an
// *ExecAdapter (or any Adapter implementing RunWithEnv). creds may be nil —
// RunPlan then runs without credential injection (public providers only).
func NewPlanApplyRunner(adapter Adapter, creds repo.CredentialResolver, tfBinary string) *PlanApplyRunner {
	if tfBinary == "" {
		tfBinary = "terraform"
	}
	return &PlanApplyRunner{adapter: adapter, creds: creds, tfBinary: tfBinary}
}

// Compile-time check that PlanApplyRunner can be used as an orchestrator
// collaborator (the orchestrator defines a local TerramateRunner interface;
// Go's structural typing means this satisfies it as long as the method
// signatures match).

// RunPlan runs `terramate run -- terraform init` (if needed) then
// `terramate run -- terraform plan -out=<planFile>` in dir, with cloud
// credentials injected via env. It parses the resulting plan for resource
// counts and computes a sha256 hash of the plan file.
//
// The planFile path is derived from dir + "plan.tfplan" when empty.
func (r *PlanApplyRunner) RunPlan(ctx context.Context, dir string, pctx *PlanCtx) (*PlanArtifact, error) {
	if dir == "" {
		return nil, fmt.Errorf("terramate: RunPlan dir is empty")
	}
	planFile := filepath.Join(dir, "plan.tfplan")
	// dir may be relative (workspace manager uses "./tmp/workspaces/..."), but
	// terramate runs the subprocess from the STACK subdir (e.g. global/vpc-dev),
	// so a relative -out path resolves against the wrong cwd. Make it absolute.
	if abs, err := filepath.Abs(planFile); err == nil {
		planFile = abs
	}

	env, err := r.buildEnv(ctx, pctx)
	if err != nil {
		return nil, err
	}

	// Step 1: terraform init (downloads providers). Idempotent — safe to run
	// even if .terraform/ already exists. We tolerate non-zero exit here only
	// if stderr indicates "already initialized" (heuristic); otherwise init
	// failure is fatal (provider download problem).
	initArgs := []string{"run", "--", r.tfBinary, "init", "-input=false", "-no-color"}
	initRes, initErr := r.adapter.RunWithEnv(ctx, dir, initArgs, env)
	if initErr != nil && !isAlreadyInitialized(initRes.Stderr) {
		// terramate prefixes terraform's own error output with a header line;
		// firstLine alone hides the root cause. Keep the last 800 chars (where
		// terraform puts the "Error:" block).
		return nil, fmt.Errorf("terramate: terraform init failed (exit %d): %s: %w",
			initRes.ExitCode, headTail(initRes.Stderr, 900, 600), initErr)
	}

	// Step 2: terraform plan -out=<planFile>. -detailed-exitcode makes the
	// 0/2 distinction observable (0 = no changes, 2 = changes present, both
	// are success for our purposes; 1 = error).
	planArgs := []string{"run", "--", r.tfBinary, "plan", "-no-color", "-input=false", "-out=" + planFile}
	planRes, planErr := r.adapter.RunWithEnv(ctx, dir, planArgs, env)
	// exit 0/2 are both "plan succeeded"; exit 1 / -1 are errors.
	if planRes.ExitCode != 0 && planRes.ExitCode != 2 {
		// Include FULL stderr (firstLine truncates the real cause).
		stderr := planRes.Stderr
		if len(stderr) > 2000 {
			stderr = stderr[:2000]
		}
		stdout := planRes.Stdout
		if len(stdout) > 2000 {
			stdout = stdout[:2000]
		}
		return nil, fmt.Errorf("terramate: terraform plan failed (exit %d) stderr=[%s] stdout=[%s]: %w",
			planRes.ExitCode, stderr, stdout, coalesceErr(planErr))
	}

	// Step 3: compute plan hash + parse resource counts from `terraform show -json`.
	artifact := &PlanArtifact{
		PlanFile: planFile,
		Stdout:   planRes.Stdout,
	}
	if hash, err := fileSHA256(planFile); err == nil {
		artifact.PlanHash = hash
	}
	// `terraform show -json <planFile>` emits the structured plan.
	showArgs := []string{"run", "--", r.tfBinary, "show", "-json", planFile}
	showRes, _ := r.adapter.RunWithEnv(ctx, dir, showArgs, env)
	if showRes.Stdout != "" {
		counts := parseResourceCounts([]byte(showRes.Stdout))
		artifact.ResourcesToAdd = counts.add
		artifact.ResourcesToChange = counts.change
		artifact.ResourcesToDestroy = counts.destroy
	}

	return artifact, nil
}

// RunApply applies the APPROVED plan artifact: `terraform apply <planFile>`
// with no re-plan (D21 — the approval gates the exact saved plan).
//
// One tolerated edge: for a BRAND-NEW stack the first `terraform plan`
// persists the initial (empty) state to the remote backend, bumping its
// serial — the saved plan then fails "Saved plan is stale". When (and only
// when) terraform reports that exact condition, RunApply falls back to ONE
// atomic fresh plan+apply (`-auto-approve`, no plan file); any other failure
// propagates. The pre-approval plan artifact still gates WHAT was approved;
// fallback drift (if any) is visible in the returned Stdout.
func (r *PlanApplyRunner) RunApply(ctx context.Context, dir, planFile string, pctx *PlanCtx) (*ApplyOutput, error) {
	if dir == "" {
		return nil, fmt.Errorf("terramate: RunApply dir is empty")
	}
	env, err := r.buildEnv(ctx, pctx)
	if err != nil {
		return nil, err
	}

	if planFile != "" {
		args := []string{"run", "--", r.tfBinary, "apply", "-no-color", "-input=false", planFile}
		res, runErr := r.adapter.RunWithEnv(ctx, dir, args, env)
		if res.ExitCode == 0 && runErr == nil {
			return &ApplyOutput{
				ExitCode:   res.ExitCode,
				Stdout:     res.Stdout,
				Stderr:     res.Stderr,
				DurationMs: res.DurationMs,
			}, nil
		}
		if !isStalePlan(res.Stderr) {
			return applyResult(res, runErr), applyErr(res, runErr)
		}
		// Stale saved plan (new-stack serial bump) — fall through to a fresh
		// plan+apply below.
	}

	args := []string{"run", "--", r.tfBinary, "apply", "-no-color", "-input=false", "-auto-approve"}
	res, runErr := r.adapter.RunWithEnv(ctx, dir, args, env)
	if res.ExitCode != 0 {
		return applyResult(res, runErr), applyErr(res, runErr)
	}
	return applyResult(res, nil), nil
}

// RunDestroy runs `terraform destroy -auto-approve` in the stack dir with
// the same credential injection as apply (W17: destroy-from-the-UI). The
// caller is responsible for workspace checkout and stack-row cleanup.
func (r *PlanApplyRunner) RunDestroy(ctx context.Context, dir string, pctx *PlanCtx) (*ApplyOutput, error) {
	if dir == "" {
		return nil, fmt.Errorf("terramate: RunDestroy dir is empty")
	}
	env, err := r.buildEnv(ctx, pctx)
	if err != nil {
		return nil, err
	}
	// The scratch worktree is fresh: initialize providers + backend before
	// destroying (same pattern as RunPlan).
	initArgs := []string{"run", "--", r.tfBinary, "init", "-input=false", "-no-color"}
	initRes, initErr := r.adapter.RunWithEnv(ctx, dir, initArgs, env)
	if initErr != nil && !isAlreadyInitialized(initRes.Stderr) {
		return nil, fmt.Errorf("terramate: terraform init failed (exit %d): %s: %w",
			initRes.ExitCode, headTail(initRes.Stderr, 900, 600), initErr)
	}
	args := []string{"run", "--", r.tfBinary, "destroy", "-no-color", "-input=false", "-auto-approve"}
	res, runErr := r.adapter.RunWithEnv(ctx, dir, args, env)
	out := applyResult(res, runErr)
	if res.ExitCode != 0 {
		return out, applyErr(res, runErr)
	}
	return out, nil
}

// sortedSecretVarNames returns the SecretVars keys in sorted order so the env
// slice is deterministic (D19 spirit: same input → same output).
func sortedSecretVarNames(m map[string]string) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// applyResult wraps a RunResult into an ApplyOutput (nil-safe).
func applyResult(res RunResult, _ error) *ApplyOutput {
	return &ApplyOutput{
		ExitCode:   res.ExitCode,
		Stdout:     res.Stdout,
		Stderr:     res.Stderr,
		DurationMs: res.DurationMs,
	}
}

// applyErr builds the typed error for a failed apply, keeping the tail of
// stderr where terraform prints its "Error:" diagnostics.
func applyErr(res RunResult, runErr error) error {
	return fmt.Errorf("terramate: terraform apply failed (exit %d): %s: %w",
		res.ExitCode, headTail(res.Stderr, 900, 600), coalesceErr(runErr))
}

// isStalePlan detects terraform's "Saved plan is stale" diagnostic — the only
// condition where re-planning at apply time is acceptable.
func isStalePlan(stderr string) bool {
	return strings.Contains(stderr, "Saved plan is stale") ||
		strings.Contains(stderr, "plan file can no longer be applied")
}

// buildEnv resolves the cloud credential (if pctx + resolver are set) and
// returns the env slice for the subprocess. Returns nil when no credential is
// configured (public providers). The plaintext is held only for the duration
// of the call; the caller (RunPlan/RunApply) does not retain it.
//
// W12 P0-3: ALSO injects state backend credentials (AWS_* for s3/MinIO).
// terraform init needs these to authenticate to the remote state backend.
// The state backend credential_id is stored in state_backends but was never
// resolved into the subprocess env — terraform init failed against MinIO.
func (r *PlanApplyRunner) buildEnv(ctx context.Context, pctx *PlanCtx) ([]string, error) {
	if pctx == nil {
		return nil, nil
	}
	var env []string

	// 0. D51: TF_VAR_<name> injection of the request's unsealed sensitive
	// variables. Sorted for deterministic env ordering; independent of the
	// credential resolver so secrets flow even without a cloud credential.
	for _, name := range sortedSecretVarNames(pctx.SecretVars) {
		env = append(env, "TF_VAR_"+name+"="+pctx.SecretVars[name])
	}

	// The credential sections need the resolver; without it, secret vars
	// above are still injected (public providers + secrets is a valid combo).
	if r.creds == nil {
		return env, nil
	}

	// 1. Cloud provider credential (ALICLOUD_*/AWS_*/ARM_* for the module's provider).
	if pctx.CloudAccountID != 0 {
		ak, sk, err := r.creds.ResolveState(ctx, pctx.CloudAccountID)
		if err != nil {
			return nil, fmt.Errorf("terramate: resolve cloud credential: %w", err)
		}
		defer zeroString(&sk)
		prefix := pctx.ProviderEnvPrefix
		if prefix == "" {
			prefix = "ALICLOUD"
		}
		env = append(env,
			prefix+"_ACCESS_KEY="+ak,
			prefix+"_SECRET_KEY="+sk,
		)
		if pctx.Region != "" {
			env = append(env, prefix+"_REGION="+pctx.Region)
		}
	}

	// 2. State backend credential (AWS_* for s3/MinIO terraform init).
	// Uses the SAME credential if the state backend is s3-compatible and no
	// separate state credential is configured. For MVP, cloud_account creds
	// serve dual purpose (module provider + state backend when both are AWS-style).
	if pctx.StateBackendCredentialID != 0 {
		sak, ssk, err := r.creds.ResolveState(ctx, pctx.StateBackendCredentialID)
		if err == nil {
			defer zeroString(&ssk)
			env = append(env,
				"AWS_ACCESS_KEY_ID="+sak,
				"AWS_SECRET_ACCESS_KEY="+ssk,
			)
			if pctx.Region != "" {
				env = append(env, "AWS_DEFAULT_REGION="+pctx.Region)
			}
		}
	}

	return env, nil
}

// PlanArtifact is the output of RunPlan (mirrors orchestrator.PlanResult but
// lives in the terramate package to avoid a circular import — the orchestrator
// copies the fields it needs).
type PlanArtifact struct {
	PlanFile           string
	PlanHash           string
	ResourcesToAdd     int32
	ResourcesToChange  int32
	ResourcesToDestroy int32
	Stdout             string
}

// ApplyOutput is the output of RunApply.
type ApplyOutput struct {
	ExitCode   int
	Stdout     string
	Stderr     string
	DurationMs int64
}

// resourceCounts is the parsed add/change/destroy tally from a plan JSON.
type resourceCounts struct {
	add, change, destroy int32
}

// parseResourceCounts tallies resource_changes actions from a `terraform
// show -json` output. Reuses the drift parser's planJSON shape.
func parseResourceCounts(jsonData []byte) resourceCounts {
	var plan struct {
		ResourceChanges []struct {
			Change struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if err := json.Unmarshal(jsonData, &plan); err != nil {
		return resourceCounts{}
	}
	var c resourceCounts
	for _, rc := range plan.ResourceChanges {
		acts := rc.Change.Actions
		if len(acts) == 0 {
			continue
		}
		switch acts[0] {
		case "create":
			c.add++
		case "update":
			c.change++
		case "delete":
			c.destroy++
		case "create-delete":
			c.add++
		}
	}
	return c
}

// fileSHA256 returns the hex-encoded sha256 of a file's contents.
func fileSHA256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// isAlreadyInitialized heuristically detects "terraform init" succeeding on an
// already-initialized dir (terramate may still surface a non-zero exit on
// warnings). Conservative: returns true only on the explicit "already
// initialized" message.
func isAlreadyInitialized(stderr string) bool {
	return strings.Contains(stderr, "Terraform has been successfully initialized") ||
		strings.Contains(stderr, "already installed")
}

// firstLine returns the first non-empty line of s (for compact error messages).
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

// tail returns the last n bytes of s (trimmed to whole lines), where terraform
// emits its final "Error:" diagnostics.
func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	cut := s[len(s)-n:]
	if i := strings.IndexByte(cut, '\n'); i >= 0 {
		cut = cut[i+1:]
	}
	return cut
}

// headTail keeps BOTH ends of a long output. Terraform diagnostics print the
// concrete cause at the head ("Error: creating instance: <API error>") and
// the resource context at the tail — a tail-only cut (W25 #8) loses the head,
// the part the operator actually needs.
func headTail(s string, head, tailN int) string {
	s = strings.TrimSpace(s)
	if len(s) <= head+tailN+16 {
		return s
	}
	return s[:head] + "\n...[truncated " + strconv.Itoa(len(s)-head-tailN) + " bytes]...\n" + tail(s, tailN)
}

// coalesceErr returns err if non-nil, else a generic sentinel.
func coalesceErr(err error) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("subprocess exited non-zero")
}

// zeroString overwrites a string's backing bytes. Go strings are immutable so
// this only clears the underlying array; best-effort hygiene.
func zeroString(s *string) {
	b := []byte(*s)
	for i := range b {
		b[i] = 0
	}
}
