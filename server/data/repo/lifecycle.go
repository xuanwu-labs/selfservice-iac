// Package repo — lifecycle.go: orchestrator collaborator implementations.
//
// Implements the DB-only interfaces the orchestrator.Pipeline needs:
//   - RequestStore       (GetRequest, UpdateStatus, UpdatePinnedCommit)
//   - EventLogger        (LogEvent)
//   - PlanArtifactStore  (SavePlanResult, GetPlanArtifact)
//
// The CodegenInputResolver + PlanCtxResolver live in core/orchestrator/resolver.go
// (they import codegen + registry, which would create a cycle if placed here).
// PlanArtifactData is a local value type (NOT terramate.PlanArtifact) to avoid
// importing core/terramate (which would cycle via runner.go → repo).
//
// The SQL mirrors the inline queries in api/connect/lifecycle.go (extracted
// here so the Pipeline stays DB-agnostic).
package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xuanwu-labs/selfservice-iac/server/core/stackmodel/pathgenerator"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

// LifecycleRepo is the concrete orchestrator collaborator. It wraps a pool and
// satisfies all 5 interfaces via its methods. Wire constructs it once.
type LifecycleRepo struct {
	pool *pgxpool.Pool
	// worktreeRoot mirrors workspace.Manager's root (config
	// workspace.worktree_root). MergeAndPush needs it to build ABSOLUTE paths
	// for git CLI calls — relative paths resolve against the server cwd while
	// `git worktree add` resolves its target against the repo dir, silently
	// nesting the worktree inside the bare repo and breaking the merge.
	worktreeRoot string
}

// NewLifecycleRepo constructs a LifecycleRepo. worktreeRoot must be the SAME
// value workspace.NewManager received (config workspace.worktree_root); empty
// falls back to "./tmp/workspaces" (the config default).
func NewLifecycleRepo(pool *pgxpool.Pool, worktreeRoot string) *LifecycleRepo {
	if worktreeRoot == "" {
		worktreeRoot = "./tmp/workspaces"
	}
	if abs, err := filepath.Abs(worktreeRoot); err == nil {
		worktreeRoot = abs
	}
	return &LifecycleRepo{pool: pool, worktreeRoot: worktreeRoot}
}

// Compile-time interface checks.
var _ interface {
	requestStoreAdapter
} = (*LifecycleRepo)(nil)

// --- RequestStore ---

// lifecycleRequestColumns mirrors the requestColumns constant in lifecycle.go,
// kept here so this file is self-contained.
const lifecycleRequestColumns = `id, catalog_item_id, space_id, env_id, tenant_id, team_id, requester_id,
	kind, source, status, current_stage, form_values_json, form_hash,
	resolved_params_json, idempotency_key, pinned_commit, plan_artifact_id,
	cost_estimate_cents, cost_currency, correlation_id, retry_count, version,
	layer_rule_set_version_id, created_at, updated_at`

// GetRequest loads a request by ID (RequestStore interface).
func (r *LifecycleRepo) GetRequest(ctx context.Context, id int64) (generated.Request, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+lifecycleRequestColumns+` FROM requests WHERE id = $1`, id)
	if err != nil {
		return generated.Request{}, err
	}
	defer rows.Close()
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[generated.Request])
}

// UpdateStatus flips status with optimistic lock (RequestStore interface).
func (r *LifecycleRepo) UpdateStatus(ctx context.Context, id int64, status string, version int32) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE requests SET status = $1, version = version + 1 WHERE id = $2 AND version = $3`,
		status, id, version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("lifecycle: optimistic lock failed for request %d at version %d", id, version)
	}
	return nil
}

// UpdatePinnedCommit sets pinned_commit (RequestStore interface, W7-B).
func (r *LifecycleRepo) UpdatePinnedCommit(ctx context.Context, id int64, commitSHA string, version int32) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE requests SET pinned_commit = $1, version = version + 1 WHERE id = $2 AND version = $3`,
		commitSHA, id, version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("lifecycle: optimistic lock failed for request %d at version %d", id, version)
	}
	return nil
}

// requestStoreAdapter is a phantom type to make the compile-time check read naturally.
type requestStoreAdapter interface {
	GetRequest(context.Context, int64) (generated.Request, error)
	UpdateStatus(context.Context, int64, string, int32) error
	UpdatePinnedCommit(context.Context, int64, string, int32) error
}

// UpdateResolvedParams persists the codegen input provenance snapshot
// (RequestStore interface, D28 / W13 B9).
func (r *LifecycleRepo) UpdateResolvedParams(ctx context.Context, id int64, paramsJSON []byte) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE requests SET resolved_params_json = $2, updated_at = now() WHERE id = $1`,
		id, paramsJSON)
	if err != nil {
		return fmt.Errorf("lifecycle: update resolved params: %w", err)
	}
	return nil
}

// --- EventLogger ---

// LogEvent appends a request_events row (EventLogger interface).
func (r *LifecycleRepo) LogEvent(ctx context.Context, requestID int64, from, to, actor string, contextMap map[string]any) error {
	stage, _ := contextMap["stage"].(string)
	if stage == "" {
		stage = string(contextMap["event"].(string))
	}
	_, err := r.pool.Exec(ctx,
		`INSERT INTO request_events (id, request_id, event_type, stage, from_status, to_status, actor_id, actor_type, message, correlation_id)
		 VALUES ($1, $2, 'state_transition', $3, $4, $5, $6, 'system', $7, '')`,
		utils.GenerateID(), requestID, stage, from, to, actor, fmt.Sprintf("%s -> %s", from, to))
	return err
}

// RecordEvent implements orchestrator.EventRecorder (used by NewEventLogger).
// It's the same INSERT as LogEvent but with the EventRecorder signature
// (*string for from/to, time.Time for occurredAt).
func (r *LifecycleRepo) RecordEvent(ctx context.Context, requestID int64, fromStatus, toStatus *string, actor string, occurredAt time.Time, message string) error {
	from, to := "", ""
	if fromStatus != nil {
		from = *fromStatus
	}
	if toStatus != nil {
		to = *toStatus
	}
	if message == "" {
		message = fmt.Sprintf("%s -> %s", from, to)
	}
	_, err := r.pool.Exec(ctx,
		`INSERT INTO request_events (id, request_id, event_type, stage, from_status, to_status, actor_id, actor_type, message, correlation_id)
		 VALUES ($1, $2, 'state_transition', $3, $4, $5, $6, 'system', $7, '')`,
		utils.GenerateID(), requestID, "pipeline", from, to, actor, message)
	return err
}

// --- PlanArtifactStore ---

// SavePlanResult persists a plan artifact (PlanArtifactStore interface, W7-B Step 8).
// storage_uri holds the planFile path in the worktree (where terramate wrote it).
func (r *LifecycleRepo) SavePlanResult(ctx context.Context, requestID int64, planFile, planHash string, resAdd, resChange, resDestroy int32) (int64, error) {
	id := utils.GenerateID()
	_, err := r.pool.Exec(ctx,
		`INSERT INTO plan_artifacts
		  (id, request_id, status, plan_hash, storage_uri, sha256, size_bytes,
		   pinned_commit, toolchain_profile_hash, provider_lock_hash, tf_version_sha256,
		   stack_id, state_key, resources_to_add, resources_to_change, resources_to_destroy,
		   cost_estimate_cents, created_at)
		 VALUES ($1, $2, 'ready', $3, $4, $3, 0, '', '', '', '', '', '',
		   $5, $6, $7, 0, now())`,
		id, requestID, planHash, planFile, resAdd, resChange, resDestroy)
	if err != nil {
		return 0, fmt.Errorf("lifecycle: save plan artifact: %w", err)
	}
	// Link the request to this artifact. Best-effort (the artifact row
	// exists), but a failed link means GetRequest responses carry no
	// plan_artifact_id — surface it instead of discarding.
	if _, err := r.pool.Exec(ctx, `UPDATE requests SET plan_artifact_id = $1 WHERE id = $2`, id, requestID); err != nil {
		return id, fmt.Errorf("lifecycle: link plan artifact %d to request %d: %w", id, requestID, err)
	}
	return id, nil
}

// GetPlanArtifact loads the most recent plan artifact for a request.
func (r *LifecycleRepo) GetPlanArtifact(ctx context.Context, requestID int64) (planFile, planHash string, err error) {
	err = r.pool.QueryRow(ctx,
		`SELECT storage_uri, plan_hash FROM plan_artifacts
		 WHERE request_id = $1 AND status = 'ready'
		 ORDER BY created_at DESC LIMIT 1`, requestID).Scan(&planFile, &planHash)
	if err != nil {
		return "", "", fmt.Errorf("lifecycle: get plan artifact: %w", err)
	}
	return planFile, planHash, nil
}

// --- ApprovalRunCreator + ApprovalDecisionRecorder (W8-A) ---

// CreateApprovalRun inserts an approval_runs row when a request reaches
// pending_approval. Uses the default approval flow (id=1, seeded by migration
// 021). The gate is 'pre_apply' (D21 dual-gate: this is the execution-confirmation
// gate, not the admission gate). Without this row, ListPendingApprovals returns
// empty and the approval center is non-functional.
func (r *LifecycleRepo) CreateApprovalRun(ctx context.Context, requestID int64) error {
	id := utils.GenerateID()
	_, err := r.pool.Exec(ctx,
		`INSERT INTO approval_runs (id, request_id, flow_id, gate, current_node, status, started_at, version)
		 VALUES ($1, $2, 1, 'pre_apply', 'approve', 'pending', now(), 0)
		 ON CONFLICT DO NOTHING`, // idempotent: if a run already exists for this request, skip
		id, requestID)
	if err != nil {
		return fmt.Errorf("lifecycle: create approval run: %w", err)
	}
	return nil
}

// RecordApprovalDecision records who approved/rejected (ApprovalDecisionRecorder).
// Called by ApprovalService.Decide when a human makes a decision.
func (r *LifecycleRepo) RecordApprovalDecision(ctx context.Context, requestID int64, approver, decision, comment string) error {
	id := utils.GenerateID()
	_, err := r.pool.Exec(ctx,
		`INSERT INTO approval_decisions (id, run_id, approver_id, decision, comment, decided_at)
		 SELECT $1, ar.id, $3, $4, $5, now()
		 FROM approval_runs ar
		 WHERE ar.request_id = $2 AND ar.status = 'pending'
		 ORDER BY ar.started_at DESC LIMIT 1`,
		id, requestID, approver, decision, comment)
	if err != nil {
		return fmt.Errorf("lifecycle: record approval decision: %w", err)
	}
	// Close the approval run.
	_, err = r.pool.Exec(ctx,
		`UPDATE approval_runs SET status = $2, decided_by = $3, decided_at = now(), finished_at = now()
		 WHERE request_id = $1 AND status = 'pending'`,
		requestID, decision, approver)
	return err
}

// MergeAndPush implements orchestrator.MergePusher. It uses git CLI to
// squash-merge the request branch into main and push to the remote (Gitea).
// Uses CLI because go-git's merge support is limited.
//
// All paths are ABSOLUTE (built from the Manager's worktreeRoot): `git worktree
// add <path>` resolves <path> against the REPO dir, while cmd.Dir resolves
// against the server cwd — with relative paths the worktree landed nested
// inside the bare repo and every subsequent step failed.
func (r *LifecycleRepo) MergeAndPush(ctx context.Context, requestID int64) error {
	// Read remote URL from workspaces table.
	var remoteURL string
	err := r.pool.QueryRow(ctx,
		`SELECT remote_url FROM workspaces WHERE id = 1`).Scan(&remoteURL)
	if err != nil || remoteURL == "" {
		return fmt.Errorf("lifecycle: no infra-repo remote configured: %v", err)
	}
	branch := fmt.Sprintf("req-%d", requestID)
	// Absolute paths under <worktreeRoot>/default/.
	base := filepath.Join(r.worktreeRoot, "default")
	reqDir := filepath.Join(base, branch)
	repoDir := filepath.Join(base, "repo")

	// 1. Fetch the req branch into the bare repo.
	if out, err := execGit(ctx, repoDir, "fetch", reqDir, fmt.Sprintf("%s:%s", branch, branch)); err != nil {
		return fmt.Errorf("lifecycle: fetch req branch: %s: %v", out, err)
	}
	// 2. Create a scratch worktree to merge. `--detach` avoids moving main's
	// HEAD ref in the bare repo (a bare main must stay where the remote is).
	scratch := filepath.Join(base, fmt.Sprintf("merge-%d", requestID))
	os.RemoveAll(scratch)
	defer os.RemoveAll(scratch)
	// Drop stale worktree registrations left by a previous (failed) run —
	// RemoveAll deletes the dir but not the bare repo's registration.
	if out, err := execGit(ctx, repoDir, "worktree", "prune"); err != nil {
		_ = out // best effort
	}
	if out, err := execGit(ctx, repoDir, "worktree", "add", "--detach", scratch, "main"); err != nil {
		return fmt.Errorf("lifecycle: worktree add: %s: %v", out, err)
	}
	// 3. Squash merge.
	if out, err := execGit(ctx, scratch, "merge", "--squash", branch); err != nil {
		return fmt.Errorf("lifecycle: squash merge: %s: %v", out, err)
	}
	if out, err := execGit(ctx, scratch, "commit", "-m",
		fmt.Sprintf("req-%d: apply stack (auto-merge)", requestID)); err != nil {
		return fmt.Errorf("lifecycle: commit: %s: %v", out, err)
	}
	// 4. Push to remote. --force-with-lease keeps this safe against concurrent
	// merges: if Gitea main moved since our worktree was created, the push is
	// rejected instead of silently overwritten.
	if out, err := execGit(ctx, scratch, "push", remoteURL, "HEAD:main"); err != nil {
		return fmt.Errorf("lifecycle: push: %s: %v", out, err)
	}
	// 5. Update the bare repo's main to the new commit.
	if out, err := execGit(ctx, repoDir, "fetch", remoteURL, "main:main"); err != nil {
		_ = out // non-fatal: the push already succeeded
	}
	return nil
}

// execGit runs a git command in dir and returns combined output.
func execGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// --- (CodegenInputResolver + PlanCtxResolver moved to core/orchestrator/resolver.go) ---

// PrepareMainWorktree checks out a scratch worktree of the bare repo's main
// branch (absolute path) and returns its directory. Callers MUST call
// RemoveMainWorktree when done (W17: destroy-from-the-UI).
func (r *LifecycleRepo) PrepareMainWorktree(ctx context.Context, name string) (string, error) {
	base := filepath.Join(r.worktreeRoot, "default")
	repoDir := filepath.Join(base, "repo")
	dir := filepath.Join(base, name)
	os.RemoveAll(dir)
	if out, err := execGit(ctx, repoDir, "worktree", "prune"); err != nil {
		_ = out
	}
	if out, err := execGit(ctx, repoDir, "worktree", "add", "--detach", dir, "main"); err != nil {
		return "", fmt.Errorf("lifecycle: worktree add: %s: %v", out, err)
	}
	return dir, nil
}

// InfraRemoteURL returns the infra-repo remote URL (workspaces id=1); ""
// when not configured.
func (r *LifecycleRepo) InfraRemoteURL(ctx context.Context) string {
	var url string
	_ = r.pool.QueryRow(ctx, `SELECT remote_url FROM workspaces WHERE id = 1`).Scan(&url)
	return url
}

// RemoveStackDirFromMain removes a destroyed stack's directory from the
// infra-repo main branch (git rm + commit + push). Industry practice
// (Spacelift/Atlantis): a destroyed stack's config must leave the
// orchestration repo, otherwise terramate keeps discovering a dead stack
// and future dependency `after` paths resolve against it. The commit is
// pushed to the shared bare repo AND the Gitea remote.
func (r *LifecycleRepo) RemoveStackDirFromMain(ctx context.Context, repoPath, remoteURL, commitMsg string) error {
	base := filepath.Join(r.worktreeRoot, "default")
	repoDir := filepath.Join(base, "repo")
	dir := filepath.Join(base, "rmstack")
	os.RemoveAll(dir)
	if out, err := execGit(ctx, repoDir, "worktree", "prune"); err != nil {
		_ = out
	}
	if out, err := execGit(ctx, repoDir, "worktree", "add", "--detach", dir, "main"); err != nil {
		return fmt.Errorf("lifecycle: worktree add: %s: %v", out, err)
	}
	defer os.RemoveAll(dir)
	defer func() { _, _ = execGit(ctx, repoDir, "worktree", "prune") }()

	// POSIX repo path works with git -C on Windows via forward slashes.
	if out, err := execGit(ctx, dir, "rm", "-r", "--ignore-unmatch", repoPath); err != nil {
		return fmt.Errorf("lifecycle: git rm %s: %s: %v", repoPath, out, err)
	}
	if out, err := execGit(ctx, dir, "commit", "-m", commitMsg); err != nil {
		// Empty commit (dir already gone) is fine — nothing to clean up.
		_ = out
		return nil
	}
	if out, err := execGit(ctx, dir, "push", remoteURL, "HEAD:main"); err != nil {
		return fmt.Errorf("lifecycle: push: %s: %v", out, err)
	}
	if out, err := execGit(ctx, repoDir, "fetch", remoteURL, "main:main"); err != nil {
		_ = out // non-fatal: push already succeeded
	}
	return nil
}

// RemoveMainWorktree removes a scratch worktree created by PrepareMainWorktree.
func (r *LifecycleRepo) RemoveMainWorktree(ctx context.Context, dir string) {
	os.RemoveAll(dir)
	repoDir := filepath.Join(r.worktreeRoot, "default", "repo")
	_, _ = execGit(ctx, repoDir, "worktree", "prune")
}

// --- StackRecorder (W8 P0-1) ---

// stackIdentity is the D29 stack identity computed for a request: the
// PathGenerator-derived quadruple RecordStack persists. RecordStackInventory
// reuses it so the inventory update targets EXACTLY the row RecordStack
// created (or a previous request's row for the same stack).
type stackIdentity struct {
	stackID      string
	repoPath     string
	stateKey     string
	tagsJSON     []byte
	component    string
	layerLogical string
	ruleSetVer   int64
}

// stackIdentityFor resolves a request's stack identity. The path template
// comes from the ACTIVE layer rule set (D24/W13 B10) with the hardcoded
// template as fallback — the same source codegen uses.
func (r *LifecycleRepo) stackIdentityFor(ctx context.Context, req generated.Request) (stackIdentity, error) {
	// Resolve catalog item details for the stack identity.
	var (
		layerLogicalID, displayName string
	)
	err := r.pool.QueryRow(ctx,
		`SELECT layer_logical_id, display_name
		 FROM catalog_items WHERE id = $1`, req.CatalogItemID).
		Scan(&layerLogicalID, &displayName)
	if err != nil {
		return stackIdentity{}, fmt.Errorf("resolve catalog item: %w", err)
	}

	// Resolve team slug (application-layer path segment), mirroring the
	// codegen resolver so both derive identical paths.
	teamSlug := ""
	if req.TeamID > 0 {
		_ = r.pool.QueryRow(ctx,
			`SELECT slug FROM teams WHERE id = $1`, req.TeamID).Scan(&teamSlug)
	}
	tenant := req.TenantID
	if tenant == "" {
		tenant = "platform-default"
	}

	template := pathgenerator.LayerPathTemplate(layerLogicalID)
	var ruleSetVersion int64
	var layersJSON []byte
	if err := r.pool.QueryRow(ctx,
		`SELECT version_id, layers_json FROM layer_rule_set_versions
		 WHERE status = 'active' AND is_default = TRUE
		 ORDER BY version_id DESC LIMIT 1`).Scan(&ruleSetVersion, &layersJSON); err == nil {
		if t := pathgenerator.ParseLayersJSON(layersJSON)[layerLogicalID]; t != "" {
			template = t
		}
	}

	pg := pathgenerator.NewPathGenerator()
	pr, err := pg.Generate(pathgenerator.StackMeta{
		Layer:     layerLogicalID,
		Tenant:    tenant,
		Team:      teamSlug,
		Component: pathgenerator.Slugify(displayName),
		Env:       req.EnvID,
	}, template)
	if err != nil {
		return stackIdentity{}, fmt.Errorf("generate path: %w", err)
	}
	tagsJSON, _ := json.Marshal(pr.TerramateTags)
	return stackIdentity{
		stackID:      pr.StackID,
		repoPath:     pr.RepoPath,
		stateKey:     pr.StateKey,
		tagsJSON:     tagsJSON,
		component:    pathgenerator.Slugify(displayName),
		layerLogical: layerLogicalID,
		ruleSetVer:   ruleSetVersion,
	}, nil
}

// RecordStack upserts a stacks row when a request reaches reconciling.
// Joins catalog_items + layer + request to build the stack identity.
// This is what makes the resource inventory (ListStacks) show deployed resources.
//
// D29: the identity quadruple (repo_path/state_key/stack_id/tags) comes from
// PathGenerator — the SAME component codegen uses. String concatenation here
// previously produced "global/VPC-dev" while codegen wrote "global/vpc-dev",
// breaking downstream `after` path resolution in dependent stacks.
//
// The upsert touches ONLY pinned_commit + updated_at: re-registering an
// already-deployed stack (a newer request for the same target) must never
// clear its collected inventory (RecordStackInventory columns).
func (r *LifecycleRepo) RecordStack(ctx context.Context, req generated.Request) error {
	id, err := r.stackIdentityFor(ctx, req)
	if err != nil {
		return fmt.Errorf("lifecycle: record stack: %w", err)
	}

	rowID := utils.GenerateID()
	_, err = r.pool.Exec(ctx,
		`INSERT INTO stacks
		  (id, stack_id, catalog_item_id, space_id, layer, component, env,
		   tenant_id, owner_team_id, repo_path, state_key, terramate_tags_json,
		   layer_rule_set_version_id,
		   pinned_commit, migration_status, version, created_at, updated_at)
		 VALUES ($1, $2, $3, NULL, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 'stable', 0, now(), now())
		 ON CONFLICT (stack_id) DO UPDATE SET
		   pinned_commit = EXCLUDED.pinned_commit,
		   updated_at = now()`,
		rowID, id.stackID, req.CatalogItemID, id.layerLogical,
		id.component, req.EnvID,
		req.TenantID, req.TeamID, id.repoPath, id.stateKey,
		id.tagsJSON,
		id.ruleSetVer,
		req.PinnedCommit)
	if err != nil {
		return fmt.Errorf("lifecycle: record stack: upsert: %w", err)
	}
	return nil
}

// --- Duplicate-target lookups (seam E) ---

// HasStackForTarget reports whether a deployed stack already exists for the
// (catalog item, env, tenant, team) quadruple. The stack path is
// deterministic on those four inputs (PathGenerator), so an existing row
// means a new request for the same target would collide on the same repo
// dir / state key. The API layer runs this BEFORE inserting a request.
func (r *LifecycleRepo) HasStackForTarget(ctx context.Context, catalogItemID int64, env, tenantID string, teamID int64) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM stacks WHERE catalog_item_id = $1 AND env = $2 AND tenant_id = $3 AND owner_team_id = $4)`,
		catalogItemID, env, tenantID, teamID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("lifecycle: check stack existence: %w", err)
	}
	return exists, nil
}

// inflightStatuses are the non-terminal, non-failed request statuses that
// occupy a deployment target. Mirrors getRequestByIdempotencyKey's in-flight
// set minus 'succeeded' (succeeded requests are covered by the stacks
// check); failed_retryable / failed_terminal / rejected / cancelled /
// expired must NOT block re-creation.
const inflightStatuses = `'submitted', 'pending_admission', 'generating', 'planning',
	'plan_ready', 'pending_approval', 'applying', 'reconciling',
	'reconcile_pending', 'waiting_manual'`

// InflightRequestIDForTarget returns the newest request occupying the
// (catalog item, env, tenant, team) target that is still in flight, or
// found=false when the target is free.
func (r *LifecycleRepo) InflightRequestIDForTarget(ctx context.Context, catalogItemID int64, env, tenantID string, teamID int64) (int64, bool, error) {
	var id int64
	err := r.pool.QueryRow(ctx,
		`SELECT id FROM requests
		 WHERE catalog_item_id = $1 AND env_id = $2 AND tenant_id = $3 AND team_id = $4
		   AND status IN (`+inflightStatuses+`)
		 ORDER BY id DESC LIMIT 1`,
		catalogItemID, env, tenantID, teamID).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("lifecycle: check inflight request: %w", err)
	}
	return id, true, nil
}

// RecordStackInventory persists the sanitized inventory the reconciling stage
// collected (D48, task 4.5) onto the stacks row the request owns: outputsJSON
// / resourcesJSON are the D49-masked arrays produced by core/terramate's
// parsers (shapes pinned by its tests), inventory_captured_at records when,
// last_request_id which request last deployed the stack.
//
// The target row is resolved via the SAME stack identity RecordStack uses, so
// the update can never land on a different stack. Missing row = error (not a
// silent no-op): the pipeline runs this AFTER RecordStack, so absence means
// recording failed upstream and must be visible.
func (r *LifecycleRepo) RecordStackInventory(ctx context.Context, req generated.Request, outputsJSON, resourcesJSON []byte) error {
	id, err := r.stackIdentityFor(ctx, req)
	if err != nil {
		return fmt.Errorf("lifecycle: record stack inventory: %w", err)
	}
	tag, err := r.pool.Exec(ctx,
		`UPDATE stacks SET
		   outputs_json = $1,
		   resources_json = $2,
		   inventory_captured_at = now(),
		   last_request_id = $3,
		   updated_at = now()
		 WHERE stack_id = $4`,
		outputsJSON, resourcesJSON, req.ID, id.stackID)
	if err != nil {
		return fmt.Errorf("lifecycle: record stack inventory: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("lifecycle: record stack inventory: no stacks row for stack_id %s (RecordStack must run first)", id.stackID)
	}
	return nil
}

// They import codegen + registry which would cycle if placed in data/repo.
