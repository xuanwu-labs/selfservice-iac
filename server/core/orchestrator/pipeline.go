package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"

	"github.com/xuanwu-labs/selfservice-iac/server/core/codegen"
	"github.com/xuanwu-labs/selfservice-iac/server/core/stackmodel/pathgenerator"
	"github.com/xuanwu-labs/selfservice-iac/server/core/terramate"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

// Pipeline collaborators are defined HERE as local interfaces (Dependency
// Inversion Principle, design D2). The concrete implementations in other
// packages satisfy them implicitly — we never import those packages' concrete
// types, only their input/output types where those are shared value types.
//
// This keeps the orchestrator testable with fakes (see pipeline_test.go) and
// decouples it from the eventual real workspace manager / river job runner.

// CodeGenerator generates a stack's file tree from a CodegenInput. Satisfied
// by *codegen.Generator (W2-05). We use codegen's own CodegenInput / FileSet
// types rather than redefining them, since those are pure value types shared
// across the codebase.
type CodeGenerator interface {
	Generate(ctx context.Context, input codegen.CodegenInput) (codegen.FileSet, error)
}

// TerramateRunner runs plan / apply via terramate in a stack directory. This
// is a HIGHER-level interface than core/terramate.Adapter (which only exposes
// a generic Run) — the orchestrator speaks in plan/apply terms so the matrix
// in state_machine.go maps directly onto method outcomes.
//
// W7-B: signatures now carry the per-request PlanCtx (credential resolution)
// and return the terramate package's own typed results to avoid redefinition.
// The concrete impl is terramate.PlanApplyRunner.
type TerramateRunner interface {
	RunPlan(ctx context.Context, dir string, pctx *terramate.PlanCtx) (*terramate.PlanArtifact, error)
	RunApply(ctx context.Context, dir, planFile string, pctx *terramate.PlanCtx) (*terramate.ApplyOutput, error)
}

// WorkspaceManager persists a generated FileSet to git and returns the commit
// SHA the request is pinned to. Phase 1 uses a stub (design D2 note); W2-07
// replaces it with the real go-git worktree implementation.
type WorkspaceManager interface {
	WriteFiles(ctx context.Context, requestID int64, files codegen.FileSet) (commitSHA string, err error)
	// CheckoutCommit checks out the given commitSHA for the request's worktree
	// and returns the absolute path to the working directory. Used by the
	// planning/applying stages to run terramate at the exact pinned code.
	CheckoutCommit(ctx context.Context, requestID int64, commitSHA string) (workDir string, err error)
}

// Request is the orchestrator-local alias for the sqlc-generated Request row.
// Aliasing keeps function signatures short and lets us swap the row type later
// without churn across this package.
type Request = generated.Request

// RequestStore is the persistence interface the Pipeline needs: read the
// current row (status + version + form values) and update status with
// optimistic locking (version is the lock token — design D1 / migration 005
// "version INTEGER ... optimistic lock").
type RequestStore interface {
	GetRequest(ctx context.Context, id int64) (Request, error)
	UpdateStatus(ctx context.Context, id int64, status string, version int32) error
	// UpdatePinnedCommit pins the request to a specific infra-repo commit SHA
	// after codegen commits the generated files. version is the optimistic-lock
	// token (same as UpdateStatus). W7-B.
	UpdatePinnedCommit(ctx context.Context, id int64, commitSHA string, version int32) error
	// UpdateResolvedParams persists the codegen INPUT provenance snapshot to
	// requests.resolved_params_json (D28 invariant: "MUST 在 codegen 完成后写").
	// W13 B9.
	UpdateResolvedParams(ctx context.Context, id int64, paramsJSON []byte) error
}

// EventLogger appends a request_events row for every state transition (D5).
// The real implementation writes to the request_events table; tests use the
// in-memory recorder in events.go.
type EventLogger interface {
	LogEvent(ctx context.Context, requestID int64, from, to string, actor string, context map[string]any) error
}

// PlanArtifactStore persists the plan result between the planning stage and
// the applying stage (the state machine forces a pending_approval wait
// between them, so the planFile path + hash MUST be durable). W7-B Step 8.
// Uses primitive params (not a struct) so any package can implement it without
// importing orchestrator's types.
type PlanArtifactStore interface {
	// SavePlanResult stores the plan artifact for a request. Returns the
	// artifact ID (used for later retrieval / display).
	SavePlanResult(ctx context.Context, requestID int64, planFile, planHash string, resAdd, resChange, resDestroy int32) (artifactID int64, err error)
	// GetPlanArtifact loads the most recent plan artifact for a request.
	// Returns the planFile path + hash so the applying stage can run
	// `terraform apply <planFile>`.
	GetPlanArtifact(ctx context.Context, requestID int64) (planFile, planHash string, err error)
}

// CodegenInputResolver resolves a request row into a fully-populated
// codegen.CodegenInput by JOINing catalog_items + module_versions +
// layer_rule_set_versions + state_backends + form_values. This is the
// orchestrator's data-access boundary for codegen (W7-B Step 3). The concrete
// impl lives in data/repo (lifecycle.go) so the Pipeline stays DB-agnostic.
type CodegenInputResolver interface {
	Resolve(ctx context.Context, req Request) (codegen.CodegenInput, error)
}

// PlanCtxResolver resolves a request into the terramate.PlanCtx (cloud account
// ID + region + provider prefix for credential injection). MVP uses the
// cloud_account's bootstrap credential.
type PlanCtxResolver interface {
	ResolvePlanCtx(ctx context.Context, req Request) (*terramate.PlanCtx, error)
}

// ApprovalRunCreator creates an approval_run row when a request reaches
// pending_approval (W8-A GAP A fix). Without this, ListPendingApprovals always
// returns empty and the approval center is non-functional.
type ApprovalRunCreator interface {
	CreateApprovalRun(ctx context.Context, requestID int64) error
}

// StackRecorder upserts a stacks row when a request reaches reconciling
// (W8 P0-1). Without this, the resource inventory (ListStacks) is permanently
// empty because no path writes stacks rows.
type StackRecorder interface {
	RecordStack(ctx context.Context, req Request) error
}

// InventoryCollector collects the sanitized stack inventory (Terraform outputs
// + resource list, D49-masked) from a deployed stack's directory. Satisfied by
// *terramate.PlanApplyRunner (D48 — same adapter + credential env as apply).
type InventoryCollector interface {
	CollectInventory(ctx context.Context, dir string, pctx *terramate.PlanCtx) (*terramate.StackInventory, error)
}

// StackInventoryRecorder persists a collected inventory onto the stacks row
// matching req. Primitive params (outputsJSON / resourcesJSON) so any package
// can implement it without importing orchestrator or terramate types — same
// pattern as PlanArtifactStore. Satisfied by *repo.LifecycleRepo.
type StackInventoryRecorder interface {
	RecordStackInventory(ctx context.Context, req Request, outputsJSON, resourcesJSON []byte) error
}

// Pipeline drives a single request through its lifecycle stages (design D2,
// D4). It is constructed once (via wire) and called per request. Each call to
// Execute resumes from the request's current status and runs forward until it
// hits a wait point (plan_ready awaits approval; reconciling awaits success)
// or a terminal/error state.
// MergePusher pushes a request's generated code to the shared infra-repo
// (Gitea). Called at reconciling so that subsequent requests' worktrees
// (fresh clones from Gitea) can see this stack for dependency resolution.
type MergePusher interface {
	MergeAndPush(ctx context.Context, requestID int64) error
}

type Pipeline struct {
	codegen           CodeGenerator
	terramate         TerramateRunner
	workspace         WorkspaceManager
	store             RequestStore
	events            EventLogger
	resolver          CodegenInputResolver
	planStore         PlanArtifactStore
	planCtxRes        PlanCtxResolver
	approvalRun       ApprovalRunCreator
	stackRecorder     StackRecorder
	merger            MergePusher
	inventory         InventoryCollector
	inventoryRecorder StackInventoryRecorder
}

// NewPipeline constructs a Pipeline from its injected collaborators.
// resolver / planStore / planCtxRes / approvalRun may be nil for tests.
func NewPipeline(
	cg CodeGenerator,
	tr TerramateRunner,
	ws WorkspaceManager,
	store RequestStore,
	events EventLogger,
	resolver CodegenInputResolver,
	planStore PlanArtifactStore,
	planCtxRes PlanCtxResolver,
	approvalRun ApprovalRunCreator,
	stackRecorder StackRecorder,
	merger MergePusher,
) *Pipeline {
	return &Pipeline{
		codegen:       cg,
		terramate:     tr,
		workspace:     ws,
		store:         store,
		events:        events,
		resolver:      resolver,
		planStore:     planStore,
		planCtxRes:    planCtxRes,
		approvalRun:   approvalRun,
		stackRecorder: stackRecorder,
		merger:        merger,
	}
}

// SetInventoryCollector wires the optional reconciling-stage inventory
// collection (D48). Both collaborators MUST be set for collection to run; the
// setter form keeps NewPipeline's call sites (the composition root in
// cmd/server/wire.go, tests) unchanged. collector is typically *terramate.PlanApplyRunner and
// recorder *repo.LifecycleRepo.
func (p *Pipeline) SetInventoryCollector(collector InventoryCollector, recorder StackInventoryRecorder) {
	p.inventory = collector
	p.inventoryRecorder = recorder
}

// Execute reads the request's current status and runs the corresponding stage.
// It loops forward across stages (submitted -> generating -> planning ->
// plan_ready) until it reaches a wait point or a terminal state, then returns.
//
// Stage outcomes map to events via Transition (state_machine.go); on any
// execution failure the request is moved to the appropriate failure state and
// the error is returned to the caller (the executor / job runner) so it can
// surface the failure and schedule a retry if the new state is retryable.
//
// Phase 1 (design D4): runs synchronously. A context timeout per stage should
// be applied by the caller (open question in design.md); we honour ctx here.
// Retry transitions a failed_retryable request back to generating via the
// state machine's RetryEvent so a subsequent Execute re-drives the pipeline.
// W25 #12: without this the retry button was a silent no-op (Execute's
// default branch treats reserved states as "external action expected").
func (p *Pipeline) Retry(ctx context.Context, requestID int64, actor string) error {
	req, err := p.store.GetRequest(ctx, requestID)
	if err != nil {
		return fmt.Errorf("orchestrator: get request %d: %w", requestID, err)
	}
	if req.Status != StatusFailedRetryable {
		return fmt.Errorf("orchestrator: retry only valid for failed_retryable, got %q", req.Status)
	}
	return p.advance(ctx, req, RetryEvent, actor)
}

func (p *Pipeline) Execute(ctx context.Context, requestID int64) error {
	for {
		req, err := p.store.GetRequest(ctx, requestID)
		if err != nil {
			return fmt.Errorf("orchestrator: get request %d: %w", requestID, err)
		}

		switch req.Status {
		case StatusSubmitted:
			// submit -> generating, then fall through to the generating stage
			// in the next loop iteration.
			if err := p.advance(ctx, req, SubmitEvent, "pipeline"); err != nil {
				return err
			}
			continue

		case StatusGenerating:
			if err := p.runGenerating(ctx, req); err != nil {
				return err
			}
			continue

		case StatusPlanning:
			if err := p.runPlanning(ctx, req); err != nil {
				return err
			}
			continue

		case StatusPlanReady:
			// Hand off to the approval subsystem; Execute returns and waits.
			if err := p.advance(ctx, req, RequestApprovalEvent, "pipeline"); err != nil {
				return err
			}
			// W8-A: create an approval_run so ListPendingApprovals can find it.
			// The request is already parked at pending_approval, so a failure
			// here must not fail Execute — but the approval center would show
			// NOTHING for this request, so surface it instead of discarding.
			if p.approvalRun != nil {
				if err := p.approvalRun.CreateApprovalRun(ctx, req.ID); err != nil {
					log.Printf("[pipeline] request %d: approval run creation failed (approval center will NOT list this request): %v", req.ID, err)
				}
			}
			return nil

		case StatusPendingApproval:
			// Awaiting a human decision — nothing for the Pipeline to do.
			return nil

		case StatusApplying:
			if err := p.runApplying(ctx, req); err != nil {
				return err
			}
			continue

		case StatusReconciling:
			// W8 P0-1: record the deployed stack so it shows up in the resource
			// inventory (ListStacks). Best-effort — if recording fails, we still
			// close out to succeeded (the apply already happened).
			if p.stackRecorder != nil {
				if err := p.stackRecorder.RecordStack(ctx, req); err != nil {
					// W17 audit #4: this failure was silently swallowed —
					// applied stacks never reached the inventory. The
					// request still succeeds (apply already happened), but
					// the failure MUST be visible.
					log.Printf("[pipeline] request %d: record stack failed (inventory will NOT show this stack): %v", req.ID, err)
				}
			}
			// D48: collect the sanitized Terraform outputs + resource list from
			// the just-applied stack and persist them onto the stacks row
			// RecordStack created. Best-effort — failures never change the
			// request outcome (see collectInventory).
			p.collectInventory(ctx, req)
			// W12: push the generated code to the infra-repo (Gitea) so that
			// subsequent requests' worktrees can see this stack (dependency
			// resolution reads the shared repo state via cross-layer.tf).
			// Best-effort for the request outcome (the apply already happened)
			// — but a failure MUST be visible: unpushed code silently breaks
			// every downstream dependency's `after` path + remote_state.
			if p.merger != nil {
				if err := p.merger.MergeAndPush(ctx, req.ID); err != nil {
					log.Printf("[pipeline] request %d: merge-and-push failed (code NOT in infra-repo main): %v", req.ID, err)
				}
			}
			return p.advance(ctx, req, ReconcileDoneEvent, "pipeline")

		case StatusSucceeded, StatusRejected, StatusCancelled, StatusFailedTerminal:
			// Terminal — nothing to do.
			return nil

		default:
			// Reserved / out-of-band states (failed_retryable, waiting_manual,
			// blocked_*, paused_drift, expired, reconcile_pending). Phase 1
			// Pipeline does not auto-drive these; an external action (retry,
			// resume, reconciler) is expected to move them first.
			return nil
		}
	}
}

// runGenerating is the generating stage: codegen produces a FileSet, the
// workspace manager commits it, and the request advances to planning.
// Failure at either step -> failed_retryable (gen_fail).
func (p *Pipeline) runGenerating(ctx context.Context, req Request) error {
	// W7-B: resolve the real CodegenInput from the request row (catalog +
	// module + layer + backend + form values). When no resolver is wired
	// (tests), fall back to an empty input (codegen produces minimal files).
	var input codegen.CodegenInput
	if p.resolver != nil {
		var err error
		input, err = p.resolver.Resolve(ctx, req)
		if err != nil {
			return p.fail(ctx, req, GenFailEvent, "resolver", fmt.Errorf("resolve codegen input: %w", err))
		}
	}

	files, err := p.codegen.Generate(ctx, input)
	if err != nil {
		return p.fail(ctx, req, GenFailEvent, "codegen", fmt.Errorf("generate: %w", err))
	}

	commitSHA, err := p.workspace.WriteFiles(ctx, req.ID, files)
	if err != nil {
		// git commit failure is retryable (transient: lock contention, network).
		return p.fail(ctx, req, GenFailEvent, "workspace", fmt.Errorf("write files: %w", err))
	}

	// W7-B: pin the request to the committed SHA so the planning stage can
	// checkout the exact code. UpdatePinnedCommit increments the version (like
	// UpdateStatus), so we bump req.Version to keep the in-memory copy in sync
	// for the subsequent advance() call.
	if p.store != nil {
		if err := p.store.UpdatePinnedCommit(ctx, req.ID, commitSHA, req.Version); err != nil {
			return p.fail(ctx, req, GenFailEvent, "store", fmt.Errorf("pin commit: %w", err))
		}
		req.Version++ // keep in-memory version in sync with the DB increment

		// D28 provenance: persist the codegen input snapshot (defaults, user
		// form values, governance tags, dependency refs) so any generated
		// file is auditable back to its sources. Best-effort — a provenance
		// write failure must not fail the request, but the audit gap must be
		// visible.
		if snap, err := json.Marshal(input.ProvenanceSnapshot()); err == nil {
			if err := p.store.UpdateResolvedParams(ctx, req.ID, snap); err != nil {
				log.Printf("[pipeline] request %d: provenance snapshot write failed (resolved_params_json stays empty): %v", req.ID, err)
			}
		}
	}

	if err := p.advance(ctx, req, GenDoneEvent, "pipeline"); err != nil {
		return err
	}
	return nil
}

// stackSubdir re-derives the target stack's repo-relative directory for the
// request (PathGenerator is deterministic — same inputs, same path). Plan and
// apply MUST run inside the SINGLE target stack dir: `terramate run` from the
// request root would visit every stack in the worktree (e.g. re-applying the
// upstream VPC when only the VSwitch was approved) and concurrent stacks would
// overwrite the shared plan.tfplan.
func (p *Pipeline) stackSubdir(ctx context.Context, req Request) (string, error) {
	if p.resolver == nil {
		return "", nil
	}
	input, err := p.resolver.Resolve(ctx, req)
	if err != nil {
		return "", fmt.Errorf("resolve codegen input: %w", err)
	}
	pr, err := pathgenerator.NewPathGenerator().Generate(input.Meta, input.PathTemplate)
	if err != nil {
		return "", fmt.Errorf("generate stack path: %w", err)
	}
	return pr.RepoPath, nil
}

// stackDir resolves the working directory stages that RUN terramate against
// the request's pinned code must use: worktree checkout + the SINGLE target
// stack subdir (see stackSubdir). Plan, apply and the reconciling-stage
// inventory collection all run in this exact directory. The returned stage
// names the collaborator that failed ("workspace" / "resolver") so failure
// events keep their actor attribution.
func (p *Pipeline) stackDir(ctx context.Context, req Request) (dir, stage string, err error) {
	dir = workDir(req.ID)
	if p.workspace != nil && req.PinnedCommit != nil && *req.PinnedCommit != "" {
		var checkoutErr error
		dir, checkoutErr = p.workspace.CheckoutCommit(ctx, req.ID, *req.PinnedCommit)
		if checkoutErr != nil {
			return "", "workspace", fmt.Errorf("checkout commit: %w", checkoutErr)
		}
	}
	sub, subErr := p.stackSubdir(ctx, req)
	if subErr != nil {
		return "", "resolver", subErr
	}
	if sub != "" {
		dir = filepath.Join(dir, filepath.FromSlash(sub))
	}
	return dir, "", nil
}

// runPlanning is the planning stage: terramate runs `terraform plan` in the
// stack dir. On success -> plan_ready; on failure -> failed_retryable.
func (p *Pipeline) runPlanning(ctx context.Context, req Request) error {
	// W7-B: checkout the pinned commit to get the real workdir.
	dir := workDir(req.ID)
	if p.workspace != nil && req.PinnedCommit != nil && *req.PinnedCommit != "" {
		var err error
		dir, err = p.workspace.CheckoutCommit(ctx, req.ID, *req.PinnedCommit)
		if err != nil {
			return p.fail(ctx, req, PlanFailEvent, "workspace", fmt.Errorf("checkout commit: %w", err))
		}
	}
	// Scope execution to the single target stack (see stackSubdir).
	sub, err := p.stackSubdir(ctx, req)
	if err != nil {
		return p.fail(ctx, req, PlanFailEvent, "resolver", err)
	}
	if sub != "" {
		dir = filepath.Join(dir, filepath.FromSlash(sub))
	}
	// Resolve cloud credentials for the subprocess env.
	var pctx *terramate.PlanCtx
	if p.planCtxRes != nil {
		var err error
		pctx, err = p.planCtxRes.ResolvePlanCtx(ctx, req)
		if err != nil {
			return p.fail(ctx, req, PlanFailEvent, "planctx", fmt.Errorf("resolve plan ctx: %w", err))
		}
	}

	result, err := p.terramate.RunPlan(ctx, dir, pctx)
	if err != nil {
		return p.fail(ctx, req, PlanFailEvent, "terramate", fmt.Errorf("run plan: %w", err))
	}

	// W7-B: persist the plan artifact so the applying stage can recover the
	// planFile path after the pending_approval wait. Best-effort for the
	// request outcome, but a lost artifact means the later apply runs with an
	// empty planFile — that must be visible.
	if p.planStore != nil && result != nil {
		if _, err := p.planStore.SavePlanResult(ctx, req.ID,
			result.PlanFile, result.PlanHash,
			result.ResourcesToAdd, result.ResourcesToChange, result.ResourcesToDestroy); err != nil {
			log.Printf("[pipeline] request %d: save plan artifact failed (apply will run WITHOUT the saved plan file): %v", req.ID, err)
		}
	}

	if err := p.advance(ctx, req, PlanDoneEvent, "pipeline"); err != nil {
		return err
	}
	return nil
}

// runApplying is the apply stage: terramate runs `terraform apply` against the
// saved plan. On success -> reconciling; on transient failure ->
// failed_retryable; on permanent failure -> failed_terminal; on interruption
// (context cancel / executor heartbeat loss) -> waiting_manual.
func (p *Pipeline) runApplying(ctx context.Context, req Request) error {
	// W7-B: checkout the pinned commit + scope to the single target stack —
	// the same directory the reconciling-stage inventory collection reuses
	// (see stackDir). Terramate run from the request root would re-apply
	// EVERY stack.
	dir, stage, err := p.stackDir(ctx, req)
	if err != nil {
		return p.fail(ctx, req, ApplyTransientFailEvent, stage, err)
	}
	// W7-B: recover the planFile from the plan artifact store (the plan stage
	// persisted it before the pending_approval wait). Empty = no plan stored;
	// the runner then refuses to apply (terramate.ErrPlanMissing). A stale
	// plan is planned again and applied only when its changes are the approved
	// ones (terramate.ErrPlanDrifted otherwise, which fails as transient: a
	// retry plans again and needs a new approval).
	planFile := ""
	if p.planStore != nil {
		pf, _, err := p.planStore.GetPlanArtifact(ctx, req.ID)
		if err == nil {
			planFile = pf
		}
	}
	// Resolve cloud credentials for the subprocess env.
	var pctx *terramate.PlanCtx
	if p.planCtxRes != nil {
		var err error
		pctx, err = p.planCtxRes.ResolvePlanCtx(ctx, req)
		if err != nil {
			return p.fail(ctx, req, ApplyTransientFailEvent, "planctx", fmt.Errorf("resolve plan ctx: %w", err))
		}
	}
	result, err := p.terramate.RunApply(ctx, dir, planFile, pctx)
	if err != nil {
		// Context cancellation means the executor lost the handle (heartbeat
		// loss / shutdown) — route to waiting_manual so a human or a resume
		// picks it up, rather than burning a retry.
		if ctx.Err() != nil {
			return p.fail(ctx, req, ApplyInterruptedEvent, "executor", fmt.Errorf("apply interrupted: %w", err))
		}
		// Heuristic: a non-zero exit code with a recoverable shape (timeout /
		// 429) is transient; anything else is treated as permanent for Phase 1.
		// W2-08 refines this with provider error classification.
		evt := ApplyTransientFailEvent
		if isPermanentApplyFailure(result, err) {
			evt = ApplyPermanentFailEvent
		}
		return p.fail(ctx, req, evt, "terramate", fmt.Errorf("run apply: %w", err))
	}
	p.noteReplannedApply(ctx, req, result)

	if err := p.advance(ctx, req, ApplyDoneEvent, "pipeline"); err != nil {
		return err
	}
	return nil
}

// noteReplannedApply leaves a row on the request's timeline when the plan
// that was applied is not the approved plan file: a new stack's saved plan is
// stale by apply time, so the runner planned again and applied the new plan
// after checking that its changes are the approved ones (terramate.RunApply).
// The row does not change the request's outcome.
func (p *Pipeline) noteReplannedApply(ctx context.Context, req Request, result *terramate.ApplyOutput) {
	if result == nil || !result.Replanned || p.events == nil {
		return
	}
	log.Printf("[pipeline] request %d: the saved plan was stale; a new plan with the same changes was applied", req.ID)
	// Best-effort: the apply succeeded; an event-write failure must not
	// mask that.
	_ = p.events.LogEvent(ctx, req.ID, "", "", "pipeline", map[string]any{
		"event": "apply_replanned",
		"note":  "保存的 plan 已过期；已重新生成 plan，核对与审批内容一致后执行",
	})
}

// collectInventory is the reconciling-stage inventory collection (D48): after
// RecordStack created the stacks row, gather the sanitized Terraform outputs +
// resource list from the SAME directory the apply ran in and persist them with
// the request that produced them (task 4.4). Best-effort by spec: a failure is
// logged server-side AND written as one request_events row (NULL from/to — a
// log row, not a fake state transition) but never changes the request outcome,
// which still ends succeeded.
func (p *Pipeline) collectInventory(ctx context.Context, req Request) {
	if p.inventory == nil || p.inventoryRecorder == nil {
		return // collection not wired — inventory columns stay NULL
	}
	dir, stage, err := p.stackDir(ctx, req)
	if err != nil {
		p.logInventoryFailure(ctx, req, fmt.Errorf("resolve stack dir (%s): %w", stage, err))
		return
	}
	var pctx *terramate.PlanCtx
	if p.planCtxRes != nil {
		pctx, err = p.planCtxRes.ResolvePlanCtx(ctx, req)
		if err != nil {
			p.logInventoryFailure(ctx, req, fmt.Errorf("resolve plan ctx: %w", err))
			return
		}
	}
	inv, err := p.inventory.CollectInventory(ctx, dir, pctx)
	if err != nil {
		p.logInventoryFailure(ctx, req, err)
		return
	}
	outputsJSON, err := json.Marshal(inv.Outputs)
	if err != nil {
		p.logInventoryFailure(ctx, req, fmt.Errorf("marshal outputs: %w", err))
		return
	}
	resourcesJSON, err := json.Marshal(inv.Resources)
	if err != nil {
		p.logInventoryFailure(ctx, req, fmt.Errorf("marshal resources: %w", err))
		return
	}
	if err := p.inventoryRecorder.RecordStackInventory(ctx, req, outputsJSON, resourcesJSON); err != nil {
		p.logInventoryFailure(ctx, req, err)
	}
}

// logInventoryFailure surfaces an inventory-collection failure without
// changing the request outcome: a server log line (operators) plus one
// request_events row with NULL from/to so the UI timeline shows WHY the
// inventory is missing (spec delta "采集失败不改变结果").
func (p *Pipeline) logInventoryFailure(ctx context.Context, req Request, cause error) {
	log.Printf("[pipeline] request %d: inventory collection failed (stacks row keeps its previous inventory): %v", req.ID, cause)
	if p.events != nil {
		// Best-effort: the request already succeeded; an event-write failure
		// must not mask that.
		_ = p.events.LogEvent(ctx, req.ID, "", "", "pipeline", map[string]any{
			"event": "inventory_collect_failed",
			"error": cause.Error(),
		})
	}
}

// advance performs a single state transition end-to-end: compute the new
// status via the pure Transition function, persist it (optimistic lock on
// version), and log a request_events row. actor is who/what triggered the
// move ("pipeline", "approval", a user id, ...).
func (p *Pipeline) advance(ctx context.Context, req Request, event Event, actor string) error {
	next, err := Transition(req.Status, event)
	if err != nil {
		// A legal stage should never produce an illegal transition — this is a
		// programmer error (e.g. stage dispatched from the wrong status).
		return fmt.Errorf("orchestrator: transition %q + %s: %w", req.Status, event, err)
	}
	if err := p.store.UpdateStatus(ctx, req.ID, next, req.Version); err != nil {
		return fmt.Errorf("orchestrator: update status %d %q->%q: %w", req.ID, req.Status, next, err)
	}
	if err := p.events.LogEvent(ctx, req.ID, req.Status, next, actor, map[string]any{
		"event":   string(event),
		"version": req.Version,
	}); err != nil {
		// Logging failure must not roll back the transition — the state change
		// already happened. Surface it so the caller can alert, but the
		// request is already advanced.
		return fmt.Errorf("orchestrator: log event %d %q->%q: %w", req.ID, req.Status, next, err)
	}
	return nil
}

// advanceWithCause is advance for failure transitions: it logs ONE event
// carrying the failure cause. Previously fail() logged a cause row AND
// advance() logged a generic duplicate — every failure showed twice in the
// timeline (W29, agent-found C9).
func (p *Pipeline) advanceWithCause(ctx context.Context, req Request, event Event, actor string, cause error) error {
	next, err := Transition(req.Status, event)
	if err != nil {
		return fmt.Errorf("orchestrator: transition %q + %s: %w", req.Status, event, err)
	}
	if err := p.store.UpdateStatus(ctx, req.ID, next, req.Version); err != nil {
		return fmt.Errorf("orchestrator: update status %d %q->%q: %w", req.ID, req.Status, next, err)
	}
	if p.events != nil {
		// The status change is already persisted, so a failed event log must
		// not fail the transition — but the timeline lost the failure cause,
		// so surface it.
		if err := p.events.LogEvent(ctx, req.ID, req.Status, next, actor, map[string]any{
			"event": string(event),
			"error": cause.Error(),
		}); err != nil {
			log.Printf("[pipeline] request %d: failure-cause event log write failed (%q -> %q): %v", req.ID, req.Status, next, err)
		}
	}
	return nil
}

// fail transitions the request to a failure state and returns a wrapped error
// describing the original failure. The failure event (gen_fail / plan_fail /
// apply_*) selects the target state via Transition; the returned error lets
// the caller decide whether to retry, alert, or give up.
func (p *Pipeline) fail(ctx context.Context, req Request, event Event, actor string, cause error) error {
	// Log the failure cause BEFORE advancing so the operator can see WHY it
	// failed in request_events (not just that it transitioned).
	if advErr := p.advanceWithCause(ctx, req, event, actor, cause); advErr != nil {
		return fmt.Errorf("orchestrator: status=%q event=%s cause=%v; advance failed: %w",
			req.Status, event, cause, advErr)
	}
	return fmt.Errorf("orchestrator: request %d %q via %s: %w", req.ID, req.Status, event, cause)
}

// isPermanentApplyFailure classifies an apply error as permanent (config /
// permissions / syntax — won't succeed on retry) vs transient (rate limit /
// timeout / network). Phase 1 heuristic: an empty / nil ApplyResult with a
// non-context error is treated as permanent; a populated result with a non-zero
// exit code is transient (the process ran, it just failed — usually retryable).
// W2-08 replaces this with provider-error classification.
func isPermanentApplyFailure(result *terramate.ApplyOutput, err error) bool {
	// If we got no structured result back, the failure happened before/outside
	// terraform (e.g. binary missing, worktree missing) — treat as permanent
	// so we don't burn retries on a configuration problem.
	if result == nil {
		return err != nil
	}
	return result.ExitCode == 0 && result.Stdout == "" && result.Stderr == "" && err != nil
}

// workDir is the Phase 1 placeholder for a request's working directory. W2-07
// (workspace manager) replaces this with the real worktree path keyed by
// requestID. Centralizing it here means only one place changes.
func workDir(requestID int64) string {
	return fmt.Sprintf("/var/lib/selfservice/worktrees/%d", requestID)
}
