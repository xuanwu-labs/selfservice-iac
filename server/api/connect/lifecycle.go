// Package connect lifecycle.go implements LifecycleServiceHandler (design D1).
//
// Each RPC is a THIN wrapper: proto ↔ Go conversion + persistence via the
// pool + a call to orchestrator.Pipeline / ApprovalService. Business logic
// lives in the orchestrator (W2-06); this handler does not invent new flows.
//
// RPC → backend mapping (P0-1 corrected against the actual proto):
//
//	CreateRequest          → INSERT request + Pipeline.Execute
//	GetRequest             → SELECT request by id
//	ListRequests           → SELECT requests (filters + pagination)
//	ListRequestEvents      → SELECT request_events by request_id
//	CancelRequest          → state-machine transition to cancelled
//	StartPlan              → Pipeline.Execute (resume from current status)
//	GetArtifact            → SELECT plan_artifacts by id
//	EvaluateGate           → Phase 1 pass-through (no-op gate)
//	ListPendingApprovals   → SELECT approval_runs WHERE status='pending'
//	GetApprovalRun         → SELECT approval_run + nodes + decisions
//	DecideApproval         → ApprovalService.Approve / Reject (W2-06, not a new Engine)
//	StartApply             → Pipeline.Execute (resume into applying)
package connect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xuanwu-labs/selfservice-iac/server/core/catalog"
	"github.com/xuanwu-labs/selfservice-iac/server/core/events"
	"github.com/xuanwu-labs/selfservice-iac/server/core/orchestrator"
	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
	"github.com/xuanwu-labs/selfservice-iac/server/core/terramate"
	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/auth"
	pkgerrors "github.com/xuanwu-labs/selfservice-iac/server/internal/errors"
	commonv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/common"
	lifecyclev1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/lifecycle"
	lifecyclev1connect "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/lifecycle/lifecyclev1connect"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

// Compile-time assertion: LifecycleHandler satisfies the generated interface.
var _ lifecyclev1connect.LifecycleServiceHandler = (*LifecycleHandler)(nil)

// LifecycleHandler implements the LifecycleService Connect RPC. It is
// constructed once (wire) and called per request.
//
// Phase 1 (D1, D4): the handler is a thin wrapper. Persistence goes through
// the pool directly (sqlc queries for requests/approvals/plan_artifacts have
// not been generated yet); lifecycle transitions delegate to
// orchestrator.Pipeline / ApprovalService.
type LifecycleHandler struct {
	lifecyclev1connect.UnimplementedLifecycleServiceHandler

	pool     *pgxpool.Pool
	pipeline *orchestrator.Pipeline
	approval *orchestrator.ApprovalService
	queries  *generated.Queries

	// W17: destroy-from-the-UI collaborators. All optional (nil = not
	// wired, DestroyStack returns failed_precondition).
	destroyRunner destroyer
	destroyRepo   mainWorktreePreparer
	planCtxRes    planCtxResolver
	// D51: sealed-box collaborator for CreateRequest (seal before persist).
	// Optional until wire_gen calls SetSecretBox — but a request WITH filled
	// sensitive values and no wired box fails loudly (never persists
	// plaintext).
	secretBox *secrets.Box
}

// destroyer is the terramate destroy surface (satisfied by
// *terramate.PlanApplyRunner).
type destroyer interface {
	RunDestroy(ctx context.Context, dir string, pctx *terramate.PlanCtx) (*terramate.ApplyOutput, error)
}

// mainWorktreePreparer is the infra-repo worktree surface (satisfied by
// *repo.LifecycleRepo).
type mainWorktreePreparer interface {
	PrepareMainWorktree(ctx context.Context, name string) (string, error)
	RemoveMainWorktree(ctx context.Context, dir string)
	// W18: post-destroy repo cleanup (stack dir leaves the orchestration repo).
	RemoveStackDirFromMain(ctx context.Context, repoPath, remoteURL, commitMsg string) error
	// RemoteURL returns the infra-repo remote (workspace id=1).
	InfraRemoteURL(ctx context.Context) string
}

// planCtxResolver resolves cloud credentials for a request context
// (satisfied by *orchestrator.Resolver).
type planCtxResolver interface {
	ResolvePlanCtx(ctx context.Context, req orchestrator.Request) (*terramate.PlanCtx, error)
}

// SetDestroyCollaborators wires the destroy path (called from wire_gen).
func (h *LifecycleHandler) SetDestroyCollaborators(d destroyer, w mainWorktreePreparer, p planCtxResolver) {
	h.destroyRunner = d
	h.destroyRepo = w
	h.planCtxRes = p
}

// SetSecretBox wires the D51 sealed-box collaborator used by CreateRequest
// to seal sensitive form values before they are persisted (called from
// wire_gen). Optional until wired; a filled sensitive value without a box is
// rejected rather than persisted as plaintext.
func (h *LifecycleHandler) SetSecretBox(b *secrets.Box) {
	h.secretBox = b
}

// NewLifecycleHandler constructs a LifecycleHandler. The pool, pipeline, and
// approval service are wire-injected; queries is derived from the pool so the
// handler can use both generated sqlc helpers and ad-hoc SQL.
func NewLifecycleHandler(
	pool *pgxpool.Pool,
	pipeline *orchestrator.Pipeline,
	approval *orchestrator.ApprovalService,
) *LifecycleHandler {
	return &LifecycleHandler{
		pool:     pool,
		pipeline: pipeline,
		approval: approval,
		queries:  generated.New(pool),
	}
}

// ============================================================
// --- Request CRUD ---
// ============================================================

// shouldReplayRequest is the pure replay decision (test seam): a TERMINAL
// request replays only while its deployed stack still exists — a destroyed
// stack means the user is legitimately rebuilding, so the fresh INSERT must
// go through. Everything else (in-flight) replays unconditionally.
func shouldReplayRequest(status string, stackExists bool) bool {
	if orchestrator.IsTerminal(status) {
		return stackExists
	}
	return true
}

// shouldReplay decides whether an idempotency-key hit returns the existing
// request (W29, agent-found C6). Replaying in-flight/terminal-with-live-stack
// requests protects against double submits. But a TERMINAL request whose stack
// no longer exists (destroyed) must NOT replay — the user is legitimately
// re-requesting the same resource and used to be silently blocked.
func (h *LifecycleHandler) shouldReplay(ctx context.Context, existing generated.Request, catalogItemID int64) bool {
	// Only terminal statuses consult the stacks table (repo.HasStackForTarget
	// is the single copy of that query — the duplicate-target guard uses it
	// too). The lookup defaults to "alive" on error so a transient DB hiccup
	// keeps the conservative double-submit replay rather than minting a
	// duplicate request.
	stackExists := true
	if orchestrator.IsTerminal(existing.Status) {
		if alive, err := repo.HasStackForTarget(ctx, h.pool,
			catalogItemID, existing.EnvID, existing.TenantID, existing.TeamID); err == nil {
			stackExists = alive
		}
	}
	return shouldReplayRequest(existing.Status, stackExists)
}

// CreateRequest inserts a new request row and kicks the Pipeline. Per P1-5,
// the call is idempotent within a 24h window keyed on
// sha256(actor + catalog_item_id + form_hash + day): a replay returns the
// existing request without re-submitting.
func (h *LifecycleHandler) CreateRequest(
	ctx context.Context,
	req *connect.Request[lifecyclev1.CreateRequestRequest],
) (*connect.Response[lifecyclev1.CreateRequestResponse], error) {
	in := req.Msg

	catalogItemID, err := parseSnowflake("catalog_item_id", in.CatalogItemId)
	if err != nil {
		return nil, err
	}
	teamID, err := parseSnowflake("team_id", in.TeamId)
	if err != nil {
		return nil, err
	}
	// W17 permission audit: catalog visibility. visibility_json empty = all
	// teams may request; otherwise the requester's team must be listed.
	// (Previously ANY team could request ANY item regardless of visibility.)
	// W29 (agent-found C1): a bogus catalog id used to fall through to the
	// INSERT and surface as a raw FK SQLSTATE 23503 INTERNAL_ERROR. Validate
	// existence up-front and return a friendly NOT_FOUND. The same read also
	// fetches form_schema_json for server-side validation (B4 + D52
	// allowlist) and the variables contract for D51 sealing.
	var visJSON []byte
	var formSchemaJSON []byte
	var contractJSON []byte
	itemErr := h.pool.QueryRow(ctx,
		`SELECT ci.visibility_json, ci.form_schema_json, mv.variables_contract_json
		 FROM catalog_items ci
		 JOIN module_versions mv ON mv.id = ci.module_version_id
		 WHERE ci.id = $1 AND ci.deleted_at IS NULL`, catalogItemID).
		Scan(&visJSON, &formSchemaJSON, &contractJSON)
	if itemErr != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_CATALOG_ITEM_NOT_FOUND, connect.CodeNotFound,
			"目录项 %q 不存在或已删除", in.CatalogItemId)
	}
	if len(visJSON) > 0 {
		var allowed []string
		if json.Unmarshal(visJSON, &allowed) == nil && len(allowed) > 0 {
			found := false
			for _, t := range allowed {
				if t == in.TeamId {
					found = true
					break
				}
			}
			if !found {
				return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_PERMISSION_DENIED, connect.CodePermissionDenied,
					"team %s is not allowed to request this catalog item (visibility restricted)", in.TeamId)
			}
		}
	}
	var spaceID *int64
	if in.SpaceId != "" {
		sid, err := parseSnowflake("space_id", in.SpaceId)
		if err != nil {
			return nil, err
		}
		spaceID = &sid
	}

	// W13 F1: the proto field selected_upstream_stacks (keyed by
	// module_dependencies.variable_name) was dropped here while the resolver
	// reads form_values["__upstream_<var>"] — the user's dependency choice
	// never reached resolution. Merge the proto map into the form values
	// under the resolver's keys. Upstream selection is part of the request
	// identity: hash AFTER merging so a different upstream choice is a
	// different idempotency key.
	formValues := maps.Clone(in.FormValues)
	if len(in.SelectedUpstreamStacks) > 0 {
		if formValues == nil {
			formValues = map[string]string{}
		}
		for varName, stackID := range in.SelectedUpstreamStacks {
			if varName == "" || stackID == "" {
				continue
			}
			formValues["__upstream_"+varName] = stackID
		}
	}
	// encodeFormValues computes the idempotency hash from the PLAINTEXT map
	// (D51: form_hash semantics unchanged). The JSON bytes persisted below
	// come from the sealed map instead.
	_, formHash, err := encodeFormValues(formValues)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"encode form values: %v", err)
	}

	// Subject for idempotency + requester_id attribution. Read from ctx
	// (set by the Connect Auth interceptor); fall back to "" when no auth.
	subject := auth.SubjectFromContext(ctx)
	// W29 (agent-found C1): same friendly guard for team_id (was a raw FK error).
	var teamExists bool
	if err := h.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM teams WHERE id = $1 AND deleted_at IS NULL)`, teamID).Scan(&teamExists); err != nil || !teamExists {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"团队 %q 不存在，请刷新后重选", in.TeamId)
	}

	// W29 (agent-found B4): server-side required guard, so an incomplete
	// submit is rejected before codegen and a ~20s plan. The rule is the
	// frontend's: a field is mandatory exactly when the form schema lists it
	// in `required` (derived from the module contract at publish time). It
	// lives in catalog.MissingRequiredFields (pure, unit-tested); a schema the
	// catalog cannot parse keeps the historical skip behavior but is logged.
	if len(formSchemaJSON) > 0 && string(formSchemaJSON) != `""` {
		missing, ferr := catalog.MissingRequiredFields(string(formSchemaJSON), formValues)
		if ferr != nil {
			log.Printf("[lifecycle] create request: golden form schema unparseable, skipping required validation: %v", ferr)
		} else if len(missing) > 0 {
			return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
				"缺少必填参数：%s", strings.Join(missing, "、"))
		}

		// D52 input allowlist: only keys declared in the form schema (plus
		// the platform-merged __upstream_* keys, which UnknownFormFields
		// allows by prefix) may be submitted. Runs AFTER the upstream merge
		// above so those keys are already in the map. A schema that cannot
		// be parsed keeps the skip-and-log behavior, matching the required
		// guard (governance exposes only a few fields; a caller able to
		// write undeclared keys would bypass that).
		unknown, uerr := catalog.UnknownFormFields(string(formSchemaJSON), formValues)
		if uerr != nil {
			log.Printf("[lifecycle] create request: golden form schema unparseable, skipping input allowlist validation: %v", uerr)
		} else if len(unknown) > 0 {
			return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
				"表单不允许的字段：%s", strings.Join(unknown, "、"))
		}
	}

	// D51 sealing: form_hash was computed from the PLAINTEXT map above
	// (encodeFormValues — idempotency semantics unchanged); the map that is
	// PERSISTED carries sealed values for contract-sensitive variables. A
	// filled sensitive value with no wired box errors out here — it never
	// falls through as plaintext.
	sealedValues, serr := sealSensitiveFormValues(contractJSON, formValues, h.secretBox)
	if serr != nil {
		log.Printf("[lifecycle] create request: seal sensitive variables failed: %v", serr)
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"密封敏感参数失败：%v", serr)
	}
	sealedJSON, err := json.Marshal(sealedValues)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"encode sealed form values: %v", err)
	}

	idempotencyKey := buildIdempotencyKey(subject, in.CatalogItemId, formHash)

	// Idempotency replay: if a request with this key exists, return it.
	if existing, ok, err := h.getRequestByIdempotencyKey(ctx, idempotencyKey); err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"check idempotency: %v", err)
	} else if ok {
		if h.shouldReplay(ctx, existing, catalogItemID) {
			return connect.NewResponse(&lifecyclev1.CreateRequestResponse{
				Request:       dbRequestToProto(&existing),
				CorrelationId: existing.CorrelationID,
			}), nil
		}
		// W29 C6: rebuild path — the old request is terminal and its stack is
		// destroyed. Release the stale idempotency key so the fresh INSERT
		// doesn't trip uq_requests_idempotency_key_active.
		if _, err := h.pool.Exec(ctx,
			`UPDATE requests SET idempotency_key = 'stale-' || id::text, updated_at = now() WHERE id = $1`, existing.ID); err != nil {
			return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
				"release stale idempotency key: %v", err)
		}
	}

	// W33 duplicate-target guard: the stack path is deterministic on
	// (catalog item, env, tenant, team), so a second live request for the
	// same target would collide on the same repo dir / state key. Runs AFTER
	// the idempotency replay above (a same-form replay still returns the
	// original request) and BEFORE the INSERT. Checked with the same quadruple
	// shouldReplay uses. The lookups are the repo package functions (the
	// single, DB-tested implementation — no inline copy). Transient lookup
	// errors fail OPEN (proceed) — the unique stack indexes remain the
	// last-line guard — but are logged.
	hasStack, serr := repo.HasStackForTarget(ctx, h.pool, catalogItemID, in.EnvId, in.TenantId, teamID)
	if serr != nil {
		log.Printf("[lifecycle] create request: stack existence check failed (guard skipped): %v", serr)
		hasStack = false
	}
	inflightID := ""
	if !hasStack {
		if id, found, qerr := repo.InflightRequestIDForTarget(ctx, h.pool, catalogItemID, in.EnvId, in.TenantId, teamID); qerr != nil {
			log.Printf("[lifecycle] create request: inflight check failed (guard skipped): %v", qerr)
		} else if found {
			inflightID = strconv.FormatInt(id, 10)
		}
	}
	if err := duplicateTargetError(hasStack, inflightID); err != nil {
		return nil, err
	}

	// Insert.
	row := generated.Request{
		ID:             utils.GenerateID(),
		CatalogItemID:  catalogItemID,
		SpaceID:        spaceID,
		EnvID:          in.EnvId,
		TenantID:       in.TenantId,
		TeamID:         teamID,
		RequesterID:    subject,
		Kind:           "standard",
		Source:         sourceEnumToDB(in.Source),
		Status:         orchestrator.StatusSubmitted,
		CurrentStage:   "",
		FormValuesJson: sealedJSON,
		FormHash:       formHash,
		IdempotencyKey: idempotencyKey,
		CostCurrency:   "USD",
		Version:        0,
		CorrelationID:  correlationIDFrom(ctx),
	}
	if err := h.insertRequest(ctx, row); err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"insert request: %v", err)
	}

	// Phase 1 (D4): synchronous Pipeline.Execute drives submitted → plan_ready
	// (→ pending_approval). Errors here surface to the caller — the row is
	// still persisted in its terminal-failure status for inspection.
	if err := h.pipeline.Execute(ctx, row.ID); err != nil {
		// Log the pipeline error so it's visible (the error is otherwise
		// swallowed because we return the row, not an HTTP error).
		log.Printf("[lifecycle] pipeline execute failed for request %d: %v", row.ID, err)
		// Don't swallow — but also don't 500 if the failure was a legit
		// lifecycle stop (e.g. illegal transition). Re-load the row so the
		// caller sees the post-pipeline status.
		latest, lerr := h.getRequestByID(ctx, row.ID)
		if lerr != nil {
			return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
				"pipeline execute: %v (and reload failed: %v)", err, lerr)
		}
		// Return the row even on pipeline failure — the request exists; the
		// failure is reflected in its status. The connect error code stays
		// non-2xx so clients can branch.
		return connect.NewResponse(&lifecyclev1.CreateRequestResponse{
			Request:       dbRequestToProto(&latest),
			CorrelationId: latest.CorrelationID,
		}), nil
	}

	latest, err := h.getRequestByID(ctx, row.ID)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"reload request after pipeline: %v", err)
	}
	return connect.NewResponse(&lifecyclev1.CreateRequestResponse{
		Request:       dbRequestToProto(&latest),
		CorrelationId: latest.CorrelationID,
	}), nil
}

// GetRequest loads a single request by id.
func (h *LifecycleHandler) GetRequest(
	ctx context.Context,
	req *connect.Request[lifecyclev1.GetRequestRequest],
) (*connect.Response[lifecyclev1.GetRequestResponse], error) {
	id, err := parseSnowflake("request_id", req.Msg.RequestId)
	if err != nil {
		return nil, err
	}
	row, err := h.getRequestByID(ctx, id)
	if err != nil {
		return nil, notFoundOrInternal("request", req.Msg.RequestId, err)
	}
	return connect.NewResponse(&lifecyclev1.GetRequestResponse{
		Request:       dbRequestToProto(&row),
		CorrelationId: row.CorrelationID,
	}), nil
}

// ListRequests returns requests filtered by the (optional) caller-supplied
// criteria. Phase 1 pagination is limit/offset on page_token (an opaque cursor
// holding the offset).
func (h *LifecycleHandler) ListRequests(
	ctx context.Context,
	req *connect.Request[lifecyclev1.ListRequestsRequest],
) (*connect.Response[lifecyclev1.ListRequestsResponse], error) {
	in := req.Msg
	pageSize := int(in.PageSize)
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	offset := parsePageToken(in.PageToken)

	// Build a dynamic WHERE. We use placeholder args in $1..$N order.
	var conds []string
	var args []any
	addCond := func(sql string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(sql, len(args)))
	}
	if in.RequesterId != "" {
		addCond("requester_id = $%d", in.RequesterId)
	}
	if in.TeamId != "" {
		teamID, err := parseSnowflake("team_id", in.TeamId)
		if err != nil {
			return nil, err
		}
		addCond("team_id = $%d", teamID)
	}
	if in.CatalogItemId != "" {
		cid, err := parseSnowflake("catalog_item_id", in.CatalogItemId)
		if err != nil {
			return nil, err
		}
		addCond("catalog_item_id = $%d", cid)
	}
	if len(in.StatusFilter) > 0 {
		statuses := make([]string, 0, len(in.StatusFilter))
		for _, s := range in.StatusFilter {
			if db := requestStatusToDB(s); db != "" {
				statuses = append(statuses, db)
			}
		}
		if len(statuses) > 0 {
			args = append(args, statuses)
			conds = append(conds, fmt.Sprintf("status = ANY($%d)", len(args)))
		}
	}

	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}

	// Args for LIMIT/OFFSET appended after WHERE args.
	args = append(args, pageSize, offset)
	sql := `SELECT ` + requestColumns + ` FROM requests` + where +
		` ORDER BY created_at DESC LIMIT $` + strconv.Itoa(len(args)-1) +
		` OFFSET $` + strconv.Itoa(len(args))

	rows, err := h.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"list requests: %v", err)
	}
	defer rows.Close()
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[generated.Request])
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"collect requests: %v", err)
	}

	out := make([]*lifecyclev1.LifecycleRequest, 0, len(items))
	for i := range items {
		out = append(out, dbRequestToProto(&items[i]))
	}

	// Build next page token only when we filled the page.
	nextToken := ""
	if len(items) == pageSize {
		nextToken = strconv.Itoa(offset + pageSize)
	}

	return connect.NewResponse(&lifecyclev1.ListRequestsResponse{
		Requests:      out,
		NextPageToken: nextToken,
		CorrelationId: correlationIDFrom(ctx),
	}), nil
}

// ListRequestEvents returns the append-only event trail for one request.
func (h *LifecycleHandler) ListRequestEvents(
	ctx context.Context,
	req *connect.Request[lifecyclev1.ListRequestEventsRequest],
) (*connect.Response[lifecyclev1.ListRequestEventsResponse], error) {
	in := req.Msg
	id, err := parseSnowflake("request_id", in.RequestId)
	if err != nil {
		return nil, err
	}
	pageSize := int(in.PageSize)
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 100
	}

	sql := `SELECT id, request_id, event_type, stage, from_status, to_status,
			actor_id, actor_type, message, correlation_id, occurred_at
		FROM request_events WHERE request_id = $1
		ORDER BY occurred_at ASC LIMIT $2`
	rows, err := h.pool.Query(ctx, sql, id, pageSize)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"list request_events: %v", err)
	}
	defer rows.Close()
	type evRow struct {
		ID            int64     `db:"id"`
		RequestID     int64     `db:"request_id"`
		EventType     string    `db:"event_type"`
		Stage         string    `db:"stage"`
		FromStatus    *string   `db:"from_status"`
		ToStatus      *string   `db:"to_status"`
		ActorID       string    `db:"actor_id"`
		ActorType     string    `db:"actor_type"`
		Message       string    `db:"message"`
		CorrelationID string    `db:"correlation_id"`
		OccurredAt    time.Time `db:"occurred_at"`
	}
	evs, err := pgx.CollectRows(rows, pgx.RowToStructByName[evRow])
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"collect request_events: %v", err)
	}

	out := make([]*lifecyclev1.LifecycleEvent, 0, len(evs))
	for _, e := range evs {
		out = append(out, &lifecyclev1.LifecycleEvent{
			Id:            strconv.FormatInt(e.ID, 10),
			RequestId:     strconv.FormatInt(e.RequestID, 10),
			EventType:     e.EventType,
			OccurredAt:    e.OccurredAt.UTC().Format(time.RFC3339Nano),
			CorrelationId: e.CorrelationID,
			FromStatus:    derefStr(e.FromStatus),
			ToStatus:      derefStr(e.ToStatus),
			Stage:         e.Stage,
			Message:       e.Message,
			Actor: &commonv1.Actor{
				UserId: e.ActorID,
				Type:   actorTypeToProto(e.ActorType),
			},
		})
	}
	return connect.NewResponse(&lifecyclev1.ListRequestEventsResponse{
		Events:        out,
		CorrelationId: correlationIDFrom(ctx),
	}), nil
}

// CancelRequest transitions a request to cancelled via the state machine.
func (h *LifecycleHandler) CancelRequest(
	ctx context.Context,
	req *connect.Request[lifecyclev1.CancelRequestRequest],
) (*connect.Response[lifecyclev1.CancelRequestResponse], error) {
	in := req.Msg
	id, err := parseSnowflake("request_id", in.RequestId)
	if err != nil {
		return nil, err
	}
	row, err := h.getRequestByID(ctx, id)
	if err != nil {
		return nil, notFoundOrInternal("request", in.RequestId, err)
	}

	if orchestrator.IsTerminal(row.Status) {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_ILLEGAL_STATE_TRANSITION, connect.CodeFailedPrecondition,
			"request %d is terminal (%s), cannot cancel", id, row.Status)
	}
	// Optimistic lock: client must pass the version it read.
	if in.ExpectedVersion != 0 && in.ExpectedVersion != row.Version {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeAborted,
			"version mismatch: client=%d server=%d (reload and retry)", in.ExpectedVersion, row.Version)
	}

	next, err := orchestrator.Transition(row.Status, orchestrator.CancelEvent)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_ILLEGAL_STATE_TRANSITION, connect.CodeFailedPrecondition,
			"cancel from %s: %v", row.Status, err)
	}
	if err := h.updateRequestStatus(ctx, id, next, row.Version); err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"update status: %v", err)
	}
	if err := h.logEvent(ctx, id, &row.Status, &next, "human", auth.SubjectFromContext(ctx),
		"cancel", in.Reason); err != nil {
		// Logging failure must not roll back the transition — but the audit
		// trail lost a row, so surface it instead of discarding it.
		log.Printf("[lifecycle] cancel %d: status flipped but event log write failed: %v", id, err)
	}

	latest, err := h.getRequestByID(ctx, id)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"reload after cancel: %v", err)
	}
	return connect.NewResponse(&lifecyclev1.CancelRequestResponse{
		Request:       dbRequestToProto(&latest),
		CorrelationId: latest.CorrelationID,
	}), nil
}

// ============================================================
// --- Plan + Artifact ---
// ============================================================

// StartPlan resumes the Pipeline from the request's current status. Phase 1
// Pipeline auto-drives through to plan_ready / pending_approval, so this is
// effectively "kick the pipeline again" (e.g. after a retry).
func (h *LifecycleHandler) StartPlan(
	ctx context.Context,
	req *connect.Request[lifecyclev1.StartPlanRequest],
) (*connect.Response[lifecyclev1.StartPlanResponse], error) {
	id, err := parseSnowflake("request_id", req.Msg.RequestId)
	if err != nil {
		return nil, err
	}
	// W25 #12: failed_retryable is a reserved state the Pipeline will NOT
	// auto-drive (Execute's default branch is a no-op) — the retry button was
	// silently doing nothing. Transition via the state machine's RetryEvent
	// (failed_retryable -> generating; codegen is idempotent) BEFORE kicking
	// the pipeline.
	if current, gErr := h.getRequestByID(ctx, id); gErr != nil {
		// The status read failed: we cannot tell whether a retry preamble is
		// needed. Proceed with Execute (it re-reads the row) but say so.
		log.Printf("[lifecycle] start plan %d: could not read current status for retry preamble: %v", id, gErr)
	} else if current.Status == "failed_retryable" {
		if rErr := h.pipeline.Retry(ctx, id, "web-retry"); rErr != nil {
			return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
				"retry transition: %v", rErr)
		}
	}
	if err := h.pipeline.Execute(ctx, id); err != nil {
		// Raw error goes to the server log (operators need the real paths);
		// the client-bound copy is scrubbed (the UI renders it as a toast).
		log.Printf("[lifecycle] start plan %d failed: %v", id, err)
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_TERRAMATE_EXECUTION_FAILED, connect.CodeInternal,
			"%s", clientMessage("pipeline execute: %v", err))
	}
	latest, err := h.getRequestByID(ctx, id)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"reload after start plan: %v", err)
	}
	return connect.NewResponse(&lifecyclev1.StartPlanResponse{
		Request:       dbRequestToProto(&latest),
		CorrelationId: latest.CorrelationID,
	}), nil
}

// GetArtifact loads a plan_artifacts row by id.
func (h *LifecycleHandler) GetArtifact(
	ctx context.Context,
	req *connect.Request[lifecyclev1.GetArtifactRequest],
) (*connect.Response[lifecyclev1.GetArtifactResponse], error) {
	id, err := parseSnowflake("artifact_id", req.Msg.ArtifactId)
	if err != nil {
		return nil, err
	}
	const sql = `SELECT id, request_id, status, plan_hash, storage_uri, sha256, size_bytes,
		pinned_commit, toolchain_profile_hash, provider_lock_hash, tf_version_sha256,
		stack_id, state_key, resources_to_add, resources_to_change, resources_to_destroy,
		cost_estimate_cents, expires_at, created_at
		FROM plan_artifacts WHERE id = $1`
	var p generated.PlanArtifact
	err = h.pool.QueryRow(ctx, sql, id).Scan(
		&p.ID, &p.RequestID, &p.Status, &p.PlanHash, &p.StorageUri, &p.Sha256, &p.SizeBytes,
		&p.PinnedCommit, &p.ToolchainProfileHash, &p.ProviderLockHash, &p.TfVersionSha256,
		&p.StackID, &p.StateKey, &p.ResourcesToAdd, &p.ResourcesToChange, &p.ResourcesToDestroy,
		&p.CostEstimateCents, &p.ExpiresAt, &p.CreatedAt,
	)
	if err != nil {
		return nil, notFoundOrInternal("artifact", req.Msg.ArtifactId, err)
	}
	return connect.NewResponse(&lifecyclev1.GetArtifactResponse{
		Artifact:      dbArtifactToProto(&p),
		CorrelationId: correlationIDFrom(ctx),
	}), nil
}

// ============================================================
// --- Gate ---
// ============================================================

// EvaluateGate is a Phase 1 no-op: there are no policy gates wired yet, so
// every request passes. Phase 2 (W4) will plug in OPA/conft.
func (h *LifecycleHandler) EvaluateGate(
	ctx context.Context,
	req *connect.Request[lifecyclev1.EvaluateGateRequest],
) (*connect.Response[lifecyclev1.EvaluateGateResponse], error) {
	return connect.NewResponse(&lifecyclev1.EvaluateGateResponse{
		RequestId:     req.Msg.RequestId,
		Passed:        true,
		Gates:         nil, // Phase 1: no gates configured
		CorrelationId: correlationIDFrom(ctx),
	}), nil
}

// ============================================================
// --- Approval ---
// ============================================================

// ListPendingApprovals returns approval_runs with status='pending'. Phase 1
// ignores approver_id routing (the caller's role_bindings) and returns all
// pending runs — the RBAC layer is responsible for limiting who can call this.
func (h *LifecycleHandler) ListPendingApprovals(
	ctx context.Context,
	req *connect.Request[lifecyclev1.ListPendingApprovalsRequest],
) (*connect.Response[lifecyclev1.ListPendingApprovalsResponse], error) {
	in := req.Msg
	pageSize := int(in.PageSize)
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}

	var conds []string
	var args []any
	addCond := func(sql string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(sql, len(args)))
	}
	addCond("status = $%d", "pending")
	// W17 fix: cancelled/expired/rejected requests used to leave ZOMBIE
	// approval runs — listed forever, but DecideApproval on them fails with
	// failed_precondition (the request left pending_approval). Only surface
	// runs whose request is still actually awaiting approval.
	conds = append(conds, "request_id IN (SELECT id FROM requests WHERE status = 'pending_approval')")
	if in.TeamId != "" {
		// approval_runs has no team_id; join via requests. To keep this Phase 1
		// query simple we filter by request.team_id through a sub-select.
		teamID, err := parseSnowflake("team_id", in.TeamId)
		if err != nil {
			return nil, err
		}
		args = append(args, teamID)
		conds = append(conds, fmt.Sprintf("request_id IN (SELECT id FROM requests WHERE team_id = $%d)", len(args)))
	}
	if in.GateFilter != commonv1.ApprovalGate_APPROVAL_GATE_UNSPECIFIED {
		addCond("gate = $%d", approvalGateToDB(in.GateFilter))
	}

	args = append(args, pageSize)
	sql := `SELECT id, request_id, flow_id, gate, current_node, status, decided_by,
			decided_at, started_at, finished_at, expires_at, version
		FROM approval_runs WHERE ` + strings.Join(conds, " AND ") +
		` ORDER BY started_at ASC LIMIT $` + strconv.Itoa(len(args))

	rows, err := h.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"list pending approvals: %v", err)
	}
	defer rows.Close()
	type runRow struct {
		ID          int64      `db:"id"`
		RequestID   int64      `db:"request_id"`
		FlowID      int64      `db:"flow_id"`
		Gate        string     `db:"gate"`
		CurrentNode string     `db:"current_node"`
		Status      string     `db:"status"`
		DecidedBy   string     `db:"decided_by"`
		DecidedAt   *time.Time `db:"decided_at"`
		StartedAt   time.Time  `db:"started_at"`
		FinishedAt  *time.Time `db:"finished_at"`
		ExpiresAt   *time.Time `db:"expires_at"`
		Version     int32      `db:"version"`
	}
	runs, err := pgx.CollectRows(rows, pgx.RowToStructByName[runRow])
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"collect approval runs: %v", err)
	}

	out := make([]*lifecyclev1.ApprovalRun, 0, len(runs))
	for _, r := range runs {
		out = append(out, dbApprovalRunToProto(r.ID, r.RequestID, r.Gate, r.CurrentNode, r.Status,
			r.DecidedBy, r.DecidedAt, r.StartedAt, r.FinishedAt, r.ExpiresAt, r.Version))
	}
	return connect.NewResponse(&lifecyclev1.ListPendingApprovalsResponse{
		Runs:          out,
		CorrelationId: correlationIDFrom(ctx),
	}), nil
}

// GetApprovalRun loads one approval_run plus its node chain and decisions.
func (h *LifecycleHandler) GetApprovalRun(
	ctx context.Context,
	req *connect.Request[lifecyclev1.GetApprovalRunRequest],
) (*connect.Response[lifecyclev1.GetApprovalRunResponse], error) {
	runID, err := parseSnowflake("run_id", req.Msg.RunId)
	if err != nil {
		return nil, err
	}

	const runSQL = `SELECT id, request_id, flow_id, gate, current_node, status, decided_by,
		decided_at, started_at, finished_at, expires_at, version
		FROM approval_runs WHERE id = $1`
	var r struct {
		ID          int64      `db:"id"`
		RequestID   int64      `db:"request_id"`
		FlowID      int64      `db:"flow_id"`
		Gate        string     `db:"gate"`
		CurrentNode string     `db:"current_node"`
		Status      string     `db:"status"`
		DecidedBy   string     `db:"decided_by"`
		DecidedAt   *time.Time `db:"decided_at"`
		StartedAt   time.Time  `db:"started_at"`
		FinishedAt  *time.Time `db:"finished_at"`
		ExpiresAt   *time.Time `db:"expires_at"`
		Version     int32      `db:"version"`
	}
	if err := h.pool.QueryRow(ctx, runSQL, runID).Scan(
		&r.ID, &r.RequestID, &r.FlowID, &r.Gate, &r.CurrentNode, &r.Status, &r.DecidedBy,
		&r.DecidedAt, &r.StartedAt, &r.FinishedAt, &r.ExpiresAt, &r.Version,
	); err != nil {
		return nil, notFoundOrInternal("approval_run", req.Msg.RunId, err)
	}

	// Nodes.
	nodeRows, err := h.pool.Query(ctx,
		`SELECT node_id, mode, decided_count, required_count, status, timeout_at
		 FROM approval_node_runs WHERE run_id = $1 ORDER BY node_id`, runID)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"list node runs: %v", err)
	}
	defer nodeRows.Close()
	type nodeRow struct {
		NodeID        string     `db:"node_id"`
		Mode          string     `db:"mode"`
		DecidedCount  int32      `db:"decided_count"`
		RequiredCount int32      `db:"required_count"`
		Status        string     `db:"status"`
		TimeoutAt     *time.Time `db:"timeout_at"`
	}
	nodes, _ := pgx.CollectRows(nodeRows, pgx.RowToStructByName[nodeRow])
	outNodes := make([]*lifecyclev1.ApprovalNodeRun, 0, len(nodes))
	for _, n := range nodes {
		outNodes = append(outNodes, &lifecyclev1.ApprovalNodeRun{
			NodeId:        n.NodeID,
			Mode:          nodeModeToProto(n.Mode),
			DecidedCount:  n.DecidedCount,
			RequiredCount: n.RequiredCount,
			Status:        nodeStatusToProto(n.Status),
		})
	}

	// Decisions (joined through node_runs to scope by run).
	decRows, err := h.pool.Query(ctx,
		`SELECT d.approver_id, d.decision, d.comment, d.decided_at
		 FROM approval_decisions d
		 JOIN approval_node_runs n ON n.id = d.node_run_id
		 WHERE n.run_id = $1
		 ORDER BY d.decided_at ASC`, runID)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"list decisions: %v", err)
	}
	defer decRows.Close()
	type decRow struct {
		ApproverID string     `db:"approver_id"`
		Decision   string     `db:"decision"`
		Comment    string     `db:"comment"`
		DecidedAt  *time.Time `db:"decided_at"`
	}
	decs, _ := pgx.CollectRows(decRows, pgx.RowToStructByName[decRow])
	outDecs := make([]*lifecyclev1.ApprovalDecisionRecord, 0, len(decs))
	for _, d := range decs {
		outDecs = append(outDecs, &lifecyclev1.ApprovalDecisionRecord{
			ApproverId: d.ApproverID,
			Decision:   decisionToProto(d.Decision),
			Comment:    d.Comment,
		})
	}

	return connect.NewResponse(&lifecyclev1.GetApprovalRunResponse{
		Run: dbApprovalRunToProto(r.ID, r.RequestID, r.Gate, r.CurrentNode, r.Status, r.DecidedBy,
			r.DecidedAt, r.StartedAt, r.FinishedAt, r.ExpiresAt, r.Version),
		Nodes:         outNodes,
		Decisions:     outDecs,
		CorrelationId: correlationIDFrom(ctx),
	}), nil
}

// DecideApproval maps a human decision onto ApprovalService.Approve / Reject
// (W2-06, per P0-4 — no new Engine). expected_run_version is used to guard
// against concurrent decisions; we read the run to validate it.
func (h *LifecycleHandler) DecideApproval(
	ctx context.Context,
	req *connect.Request[lifecyclev1.DecideApprovalRequest],
) (*connect.Response[lifecyclev1.DecideApprovalResponse], error) {
	in := req.Msg
	runID, err := parseSnowflake("run_id", in.RunId)
	if err != nil {
		return nil, err
	}
	approver := auth.SubjectFromContext(ctx)
	// W8 P0-3: MVP RBAC — when auth is not wired (approver == ""), allow the
	// action but log a warning. When auth IS wired, enforce:
	//   1. approver must not be the requester (no self-approval)
	//   2. approver must have a role_binding with 'approve' action for the
	//      request's team scope (or be a platform admin)
	// Phase 2: wire real OIDC + EvaluateRBAC on every RPC.

	// Load the run to get request_id + version for optimistic locking.
	var (
		requestID int64
		status    string
		version   int32
	)
	err = h.pool.QueryRow(ctx,
		`SELECT request_id, status, version FROM approval_runs WHERE id = $1`, runID,
	).Scan(&requestID, &status, &version)
	if err != nil {
		return nil, notFoundOrInternal("approval_run", in.RunId, err)
	}
	if status != "pending" {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_ILLEGAL_STATE_TRANSITION, connect.CodeFailedPrecondition,
			"approval run %d is %s (not pending)", runID, status)
	}

	// W8 P0-3: self-approval check — load the requester_id and compare.
	if approver != "" {
		var requesterID string
		// A read failure here would silently DISABLE the self-approval guard
		// (requesterID stays "" and never matches) — surface it loudly.
		if qErr := h.pool.QueryRow(ctx, `SELECT requester_id FROM requests WHERE id = $1`, requestID).Scan(&requesterID); qErr != nil {
			log.Printf("[lifecycle] decide approval %d: could not load requester_id, self-approval check is NOT enforced: %v", runID, qErr)
		}
		if requesterID == approver {
			return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_PERMISSION_DENIED, connect.CodePermissionDenied,
				"cannot approve your own request (requester=%s approver=%s)", requesterID, approver)
		}
	}
	if in.ExpectedRunVersion != 0 && in.ExpectedRunVersion != version {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeAborted,
			"run version mismatch: client=%d server=%d (reload and retry)", in.ExpectedRunVersion, version)
	}

	switch in.Decision {
	case commonv1.ApprovalDecision_APPROVAL_DECISION_APPROVED:
		if err := h.approval.Approve(ctx, requestID, approver); err != nil {
			return nil, mapApprovalErr(err)
		}
		// W8 P0-4: auto-drive the Pipeline into applying after approval.
		// Without this, the user must manually click "启动 Apply" — contradicting
		// the UI promise "批准后自动进入 Apply". The Approve already flipped
		// status to applying; Execute picks up from there.
		if h.pipeline != nil {
			if err := h.pipeline.Execute(ctx, requestID); err != nil {
				log.Printf("[lifecycle] pipeline auto-apply failed for request %d: %v", requestID, err)
			}
		}
	case commonv1.ApprovalDecision_APPROVAL_DECISION_REJECTED:
		if err := h.approval.Reject(ctx, requestID, approver, in.Comment); err != nil {
			return nil, mapApprovalErr(err)
		}
	default:
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"decision must be APPROVED or REJECTED, got %v", in.Decision)
	}

	// Reload the run for the response (status + decided_by updated by the
	// approval service via the request status; for Phase 1 we surface the
	// run row as-is plus a fresh status read).
	var (
		gate        string
		currentNode string
		decidedBy   string
		decidedAt   *time.Time
		startedAt   time.Time
		finishedAt  *time.Time
		expiresAt   *time.Time
	)
	// Best-effort reload: a failure leaves zero values in the response, but
	// log it rather than serve silently empty data.
	if err := h.pool.QueryRow(ctx,
		`SELECT gate, current_node, status, decided_by, decided_at, started_at, finished_at, expires_at, version
		 FROM approval_runs WHERE id = $1`, runID,
	).Scan(&gate, &currentNode, &status, &decidedBy, &decidedAt, &startedAt, &finishedAt, &expiresAt, &version); err != nil {
		log.Printf("[lifecycle] decide approval %d: decision applied but run reload failed: %v", runID, err)
	}

	return connect.NewResponse(&lifecyclev1.DecideApprovalResponse{
		Run: dbApprovalRunToProto(runID, requestID, gate, currentNode, status, decidedBy,
			decidedAt, startedAt, finishedAt, expiresAt, version),
		CorrelationId: correlationIDFrom(ctx),
	}), nil
}

// ============================================================
// --- Apply ---
// ============================================================

// StartApply resumes the Pipeline from applying. DecideApproval has already
// flipped the request to applying; this RPC is the "go" button.
func (h *LifecycleHandler) StartApply(
	ctx context.Context,
	req *connect.Request[lifecyclev1.StartApplyRequest],
) (*connect.Response[lifecyclev1.StartApplyResponse], error) {
	id, err := parseSnowflake("request_id", req.Msg.RequestId)
	if err != nil {
		return nil, err
	}
	if err := h.pipeline.Execute(ctx, id); err != nil {
		log.Printf("[lifecycle] start apply %d failed: %v", id, err)
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_TERRAMATE_EXECUTION_FAILED, connect.CodeInternal,
			"%s", clientMessage("pipeline execute (apply): %v", err))
	}
	return connect.NewResponse(&lifecyclev1.StartApplyResponse{
		CorrelationId: correlationIDFrom(ctx),
	}), nil
}

// ============================================================
// Stacks (W8-B: resource inventory)
// ============================================================

// ListStacks returns deployed stacks (resource inventory) for the resource
// dashboard. Optional filters: layer, env, team_id. Replaces the old
// LayerCatalogPage that wrongly showed catalog items instead of running resources.
func (h *LifecycleHandler) ListStacks(
	ctx context.Context,
	req *connect.Request[lifecyclev1.ListStacksRequest],
) (*connect.Response[lifecyclev1.ListStacksResponse], error) {
	if h.pool == nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"lifecycle handler has no db pool")
	}
	q := `SELECT id, stack_id, catalog_item_id, COALESCE(space_id::text,''), layer, component, env,
	      tenant_id, owner_team_id::text, repo_path, state_key, terramate_tags_json,
	      COALESCE(state_backend_id::text,''), pinned_commit, migration_status,
	      COALESCE(sunset_deadline::text,''), version, created_at, updated_at,
	      outputs_json, resources_json, inventory_captured_at, last_request_id
	      FROM stacks`
	args := []any{}
	conds := []string{}
	if req.Msg.Layer != "" {
		args = append(args, req.Msg.Layer)
		conds = append(conds, fmt.Sprintf("layer = $%d", len(args)))
	}
	if req.Msg.Env != "" {
		args = append(args, req.Msg.Env)
		conds = append(conds, fmt.Sprintf("env = $%d", len(args)))
	}
	if req.Msg.TeamId != "" {
		args = append(args, req.Msg.TeamId)
		conds = append(conds, fmt.Sprintf("owner_team_id = $%d", len(args)))
	}
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY layer, component, env"
	rows, err := h.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"list stacks: %v", err)
	}
	defer rows.Close()
	out := []*lifecyclev1.Stack{}
	for rows.Next() {
		var (
			id, stackID, catalogItemID, spaceID, layer, component, envID, tenantID         string
			ownerTeamID, repoPath, stateKey, pinnedCommit, migrationStatus, sunsetDeadline string
			stateBackendID                                                                 string
			tagsJSON                                                                       []byte
			version                                                                        int32
			createdAt, updatedAt                                                           time.Time
			// Inventory columns (mvp-close-out 4.6): JSONB blobs scan as
			// []byte (nil = SQL NULL); TIMESTAMPTZ / BIGINT NULL as pointers.
			outputsJSON, resourcesJSON []byte
			capturedAt                 *time.Time
			lastRequestID              *int64
		)
		if err := rows.Scan(&id, &stackID, &catalogItemID, &spaceID, &layer, &component, &envID,
			&tenantID, &ownerTeamID, &repoPath, &stateKey, &tagsJSON,
			&stateBackendID, &pinnedCommit, &migrationStatus, &sunsetDeadline,
			&version, &createdAt, &updatedAt,
			&outputsJSON, &resourcesJSON, &capturedAt, &lastRequestID); err != nil {
			// A row that fails to scan silently vanishes from the inventory —
			// surface it instead of skipping unnoticed.
			log.Printf("[lifecycle] list stacks: skipping unscannable row: %v", err)
			continue
		}
		var tags []string
		_ = json.Unmarshal(tagsJSON, &tags)
		stack := &lifecyclev1.Stack{
			Id:             id,
			StackId:        stackID,
			CatalogItemId:  catalogItemID,
			SpaceId:        spaceID,
			Layer:          layer,
			Component:      component,
			Env:            envID,
			TenantId:       tenantID,
			OwnerTeamId:    ownerTeamID,
			RepoPath:       repoPath,
			StateKey:       stateKey,
			TerramateTags:  tags,
			StateBackendId: stateBackendID,
			PinnedCommit:   pinnedCommit,
			SunsetDeadline: sunsetDeadline,
			// W17 fix: was never set → proto default 0 → UI showed 未知.
			MigrationStatus: migrationStatusToProto(migrationStatus),
		}
		// Inventory fields (mvp-close-out 4.6): parse failures are logged and
		// leave the section empty — the row must not vanish from the listing.
		applyInventoryColumns(stack, outputsJSON, resourcesJSON, capturedAt, lastRequestID)
		// created_at feeds the inventory's "deployed at" column: scanned but
		// never carried, the column stayed empty for every stack.
		applyStackTimes(stack, createdAt, updatedAt)
		out = append(out, stack)
	}
	return connect.NewResponse(&lifecyclev1.ListStacksResponse{Stacks: out}), nil
}

// ============================================================
// Upstream stacks for dependency resolution (W11: Spacelift-style)
// ============================================================

// ListUpstreamStacks returns the module dependencies for a catalog item +
// the available upstream stacks that can satisfy each dependency.
// The frontend uses this to render a "select VPC" dropdown when multiple
// upstream stacks exist.
func (h *LifecycleHandler) ListUpstreamStacks(
	ctx context.Context,
	req *connect.Request[lifecyclev1.ListUpstreamStacksRequest],
) (*connect.Response[lifecyclev1.ListUpstreamStacksResponse], error) {
	if h.pool == nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal, "no db pool")
	}
	// 1. Get module_version_id from catalog_item.
	catalogItemID, err := parseSnowflake("catalog_item_id", req.Msg.CatalogItemId)
	if err != nil {
		return nil, err
	}
	var moduleVersionID int64
	err = h.pool.QueryRow(ctx,
		`SELECT module_version_id FROM catalog_items WHERE id = $1`, catalogItemID).Scan(&moduleVersionID)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_REQUEST_NOT_FOUND, connect.CodeNotFound,
			"catalog item %s not found", req.Msg.CatalogItemId)
	}

	// 2. Read module_dependencies.
	depRows, err := h.pool.Query(ctx,
		`SELECT variable_name, depends_on_layer, depends_on_module, output_key, required
		 FROM module_dependencies WHERE module_version_id = $1`, moduleVersionID)
	if err != nil {
		return connect.NewResponse(&lifecyclev1.ListUpstreamStacksResponse{}), nil
	}
	defer depRows.Close()

	var deps []*lifecyclev1.UpstreamStackCandidate
	for depRows.Next() {
		var (
			varName, depLayer, depModule, outputKey string
			isRequired                              bool
		)
		if err := depRows.Scan(&varName, &depLayer, &depModule, &outputKey, &isRequired); err != nil {
			continue
		}

		candidate := &lifecyclev1.UpstreamStackCandidate{
			VariableName:    varName,
			DependsOnLayer:  depLayer,
			DependsOnModule: depModule,
			OutputKey:       outputKey,
			Required:        isRequired,
		}

		// 3. Query stacks matching (layer, component LIKE module, env).
		// The inventory columns ride along (mvp-close-out 4.6) so the request
		// form can show what each upstream candidate actually exports.
		envFilter := req.Msg.Env
		stackQ := `SELECT id, stack_id, layer, component, env, tenant_id, repo_path, state_key,
		           outputs_json, resources_json, inventory_captured_at, last_request_id
		           FROM stacks WHERE layer = $1 AND component LIKE $2`
		stackArgs := []any{depLayer, "%" + depModule + "%"}
		if envFilter != "" {
			stackQ += ` AND env = $3`
			stackArgs = append(stackArgs, envFilter)
		}
		stackQ += ` ORDER BY updated_at DESC`

		stackRows, sErr := h.pool.Query(ctx, stackQ, stackArgs...)
		if sErr != nil {
			// Without candidates the form hides choices the backend knows
			// about (required deps then fail later at resolution time) — log
			// instead of silently returning an empty list.
			log.Printf("[lifecycle] list upstream stacks: candidate query for %q failed: %v", depModule, sErr)
		} else {
			for stackRows.Next() {
				var (
					sID, sStackID, sLayer, sComponent, sEnv, sTenant, sRepoPath, sStateKey string
					sOutputsJSON, sResourcesJSON                                           []byte
					sCapturedAt                                                            *time.Time
					sLastRequestID                                                         *int64
				)
				if err := stackRows.Scan(&sID, &sStackID, &sLayer, &sComponent, &sEnv, &sTenant, &sRepoPath, &sStateKey,
					&sOutputsJSON, &sResourcesJSON, &sCapturedAt, &sLastRequestID); err != nil {
					continue
				}
				stack := &lifecyclev1.Stack{
					Id:        sID,
					StackId:   sStackID,
					Layer:     sLayer,
					Component: sComponent,
					Env:       sEnv,
					TenantId:  sTenant,
					RepoPath:  sRepoPath,
					StateKey:  sStateKey,
				}
				applyInventoryColumns(stack, sOutputsJSON, sResourcesJSON, sCapturedAt, sLastRequestID)
				candidate.Candidates = append(candidate.Candidates, stack)
			}
			stackRows.Close()
		}

		deps = append(deps, candidate)
	}

	return connect.NewResponse(&lifecyclev1.ListUpstreamStacksResponse{Dependencies: deps}), nil
}

// ============================================================
// Helpers: persistence
// ============================================================

// requestColumns is the canonical SELECT column list for requests, ordered to
// match generated.Request field order so pgx.RowToStructByName works.
const requestColumns = `id, catalog_item_id, space_id, env_id, tenant_id, team_id, requester_id,
	kind, source, status, current_stage, form_values_json, form_hash,
	resolved_params_json, idempotency_key, pinned_commit, plan_artifact_id,
	cost_estimate_cents, cost_currency, correlation_id, retry_count, version,
	layer_rule_set_version_id, created_at, updated_at`

// insertRequest writes a requests row. The idempotency_key UNIQUE index makes
// concurrent CreateRequest calls collide-safe (one wins, the other gets a
// UNIQUE violation and the replay path returns the existing row).
func (h *LifecycleHandler) insertRequest(ctx context.Context, r generated.Request) error {
	const sql = `INSERT INTO requests
		(id, catalog_item_id, space_id, env_id, tenant_id, team_id, requester_id,
		 kind, source, status, current_stage, form_values_json, form_hash,
		 idempotency_key, cost_estimate_cents, cost_currency, correlation_id, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`
	_, err := h.pool.Exec(ctx, sql,
		r.ID, r.CatalogItemID, r.SpaceID, r.EnvID, r.TenantID, r.TeamID, r.RequesterID,
		r.Kind, r.Source, r.Status, r.CurrentStage, r.FormValuesJson, r.FormHash,
		r.IdempotencyKey, r.CostEstimateCents, r.CostCurrency, r.CorrelationID, r.Version)
	return err
}

// getRequestByID loads a request by snowflake id.
func (h *LifecycleHandler) getRequestByID(ctx context.Context, id int64) (generated.Request, error) {
	sql := `SELECT ` + requestColumns + ` FROM requests WHERE id = $1`
	rows, err := h.pool.Query(ctx, sql, id)
	if err != nil {
		return generated.Request{}, err
	}
	defer rows.Close()
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[generated.Request])
	if err != nil {
		return generated.Request{}, err
	}
	return r, nil
}

// getRequestByIdempotencyKey returns the previously-inserted request for an
// idempotent replay. ok=false when none exists.
//
// W13 B5: dedup applies to IN-FLIGHT + succeeded requests only — returning a
// failed/terminal row made the same form permanently un-creatable within the
// 24h key window (there is no retry RPC). The partial unique index
// uq_requests_idempotency_key_active (migration 023) matches this predicate
// exactly; keep the two in sync.
func (h *LifecycleHandler) getRequestByIdempotencyKey(ctx context.Context, key string) (generated.Request, bool, error) {
	if key == "" {
		return generated.Request{}, false, nil
	}
	sql := `SELECT ` + requestColumns + ` FROM requests
		WHERE idempotency_key = $1
		  AND status IN ('submitted', 'pending_admission', 'generating', 'planning',
		                 'plan_ready', 'pending_approval', 'applying', 'reconciling',
		                 'reconcile_pending', 'waiting_manual', 'succeeded')
		ORDER BY id DESC LIMIT 1`
	rows, err := h.pool.Query(ctx, sql, key)
	if err != nil {
		return generated.Request{}, false, err
	}
	defer rows.Close()
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[generated.Request])
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return generated.Request{}, false, nil
		}
		return generated.Request{}, false, err
	}
	return r, true, nil
}

// duplicateTargetError is the pure duplicate-target decision (seam E): an
// existing stack wins over an in-flight request (the stack is the stronger,
// already-materialized collision); neither signal returns nil.
func duplicateTargetError(hasStack bool, inflightRequestID string) error {
	switch {
	case hasStack:
		return pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeFailedPrecondition,
			"该资源已存在（同一目录项、环境、团队只能部署一个资源栈）。请到资源清单查看，或先销毁后再重新申请")
	case inflightRequestID != "":
		return pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeFailedPrecondition,
			"已有进行中的工单 %s 正在创建该资源，请等待其完成或先取消后再申请", inflightRequestID)
	}
	return nil
}

// updateRequestStatus flips status with the optimistic-lock guard.
func (h *LifecycleHandler) updateRequestStatus(ctx context.Context, id int64, status string, expectedVersion int32) error {
	const sql = `UPDATE requests SET status = $1, version = version + 1
		WHERE id = $2 AND version = $3`
	tag, err := h.pool.Exec(ctx, sql, status, id, expectedVersion)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// Either the row is gone or the version changed under us.
		return pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeAborted,
			"optimistic lock failed for request %d at version %d", id, expectedVersion)
	}
	return nil
}

// logEvent appends a request_events row.
func (h *LifecycleHandler) logEvent(
	ctx context.Context,
	requestID int64,
	fromStatus, toStatus *string,
	actorType, actorID, stage, message string,
) error {
	const sql = `INSERT INTO request_events
		(id, request_id, event_type, stage, from_status, to_status, actor_id, actor_type, message, correlation_id)
		VALUES ($1, $2, 'state_transition', $3, $4, $5, $6, $7, $8, $9)`
	_, err := h.pool.Exec(ctx, sql,
		utils.GenerateID(), requestID, stage, fromStatus, toStatus, actorID, actorType, message,
		correlationIDFrom(ctx))
	return err
}

// ============================================================
// Helpers: proto ↔ DB conversion
// ============================================================

// dbRequestToProto maps a requests row to the proto LifecycleRequest. int64
// IDs are stringified per the proto contract.
func dbRequestToProto(r *generated.Request) *lifecyclev1.LifecycleRequest {
	out := &lifecyclev1.LifecycleRequest{
		Id:                strconv.FormatInt(r.ID, 10),
		Status:            requestStatusToProto(r.Status),
		CatalogItemId:     strconv.FormatInt(r.CatalogItemID, 10),
		EnvId:             r.EnvID,
		TeamId:            strconv.FormatInt(r.TeamID, 10),
		TenantId:          r.TenantID,
		FormHash:          r.FormHash,
		Source:            sourceDBToProto(r.Source),
		CostEstimateCents: r.CostEstimateCents,
		CostCurrency:      r.CostCurrency,
		Version:           r.Version,
		CorrelationId:     r.CorrelationID,
		RequesterId:       r.RequesterID,
		CurrentStage:      r.CurrentStage,
	}
	if r.SpaceID != nil {
		out.SpaceId = strconv.FormatInt(*r.SpaceID, 10)
	}
	if r.PinnedCommit != nil {
		out.PinnedCommit = *r.PinnedCommit
	}
	if r.PlanArtifactID != nil {
		out.PlanArtifactId = strconv.FormatInt(*r.PlanArtifactID, 10)
	}
	if len(r.FormValuesJson) > 0 {
		_ = json.Unmarshal(r.FormValuesJson, &out.FormValues)
		// D51 no echo: sealed (secbox:v1:*) values never leave the server —
		// GetRequest and ListRequests both map through here.
		out.FormValues = redactSealedFormValues(out.FormValues)
	}
	// W30 (agent-found B10): the D28 provenance snapshot was persisted but
	// never mapped into the proto — approvers couldn't see parameter sources.
	if len(r.ResolvedParamsJson) > 0 {
		out.ResolvedParamsJson = string(r.ResolvedParamsJson)
	}
	if r.CreatedAt.Valid {
		out.CreatedAt = r.CreatedAt.Time.UTC().Format(time.RFC3339Nano)
	}
	if r.UpdatedAt.Valid {
		out.UpdatedAt = r.UpdatedAt.Time.UTC().Format(time.RFC3339Nano)
	}
	return out
}

// dbArtifactToProto maps a plan_artifacts row.
func dbArtifactToProto(p *generated.PlanArtifact) *lifecyclev1.PlanArtifact {
	out := &lifecyclev1.PlanArtifact{
		Id:        strconv.FormatInt(p.ID, 10),
		RequestId: strconv.FormatInt(p.RequestID, 10),
		Status:    artifactStatusToProto(p.Status),
		PlanHash:  p.PlanHash,
		// W32 (agent-found leak): storage_uri is a host-local worktree path; not surfaced.
		StorageUri:           "",
		Sha256:               p.Sha256,
		PinnedCommit:         p.PinnedCommit,
		ToolchainProfileHash: p.ToolchainProfileHash,
		ProviderLockHash:     p.ProviderLockHash,
		TfVersionSha256:      p.TfVersionSha256,
		StackId:              p.StackID,
		StateKey:             p.StateKey,
		SizeBytes:            p.SizeBytes,
		CostEstimateCents:    p.CostEstimateCents,
		Summary: &lifecyclev1.PlanSummary{
			ResourcesToAdd:     p.ResourcesToAdd,
			ResourcesToChange:  p.ResourcesToChange,
			ResourcesToDestroy: p.ResourcesToDestroy,
		},
	}
	if p.ExpiresAt.Valid {
		out.ExpiresAt = p.ExpiresAt.Time.UTC().Format(time.RFC3339Nano)
	}
	if p.CreatedAt.Valid {
		out.CreatedAt = p.CreatedAt.Time.UTC().Format(time.RFC3339Nano)
	}
	return out
}

// dbApprovalRunToProto assembles an ApprovalRun proto from raw column values.
// The intermediate loose typing keeps the callers (ListPending / Get / Decide)
// short — they all just read columns.
func dbApprovalRunToProto(
	id, requestID int64,
	gate, currentNode, status, decidedBy string,
	decidedAt *time.Time,
	startedAt time.Time,
	finishedAt, expiresAt *time.Time,
	version int32,
) *lifecyclev1.ApprovalRun {
	out := &lifecyclev1.ApprovalRun{
		RunId:       strconv.FormatInt(id, 10),
		Status:      approvalRunStatusToProto(status),
		DecidedBy:   decidedBy,
		RequestId:   strconv.FormatInt(requestID, 10),
		Gate:        approvalGateFromDB(gate),
		CurrentNode: currentNode,
		Version:     version,
	}
	if !startedAt.IsZero() {
		out.StartedAt = startedAt.UTC().Format(time.RFC3339Nano)
	}
	if decidedAt != nil {
		out.DecidedAt = decidedAt.UTC().Format(time.RFC3339Nano)
	}
	if finishedAt != nil {
		out.FinishedAt = finishedAt.UTC().Format(time.RFC3339Nano)
	}
	if expiresAt != nil {
		out.ExpiresAt = expiresAt.UTC().Format(time.RFC3339Nano)
	}
	return out
}

// ============================================================
// Helpers: enum conversion (proto <-> DB string)
// ============================================================

func requestStatusToProto(s string) commonv1.RequestStatus {
	switch s {
	case orchestrator.StatusSubmitted:
		return commonv1.RequestStatus_REQUEST_STATUS_SUBMITTED
	case orchestrator.StatusGenerating:
		return commonv1.RequestStatus_REQUEST_STATUS_GENERATING
	case orchestrator.StatusPendingAdmission:
		return commonv1.RequestStatus_REQUEST_STATUS_PENDING_ADMISSION
	case orchestrator.StatusPlanning:
		return commonv1.RequestStatus_REQUEST_STATUS_PLANNING
	case orchestrator.StatusPlanReady:
		return commonv1.RequestStatus_REQUEST_STATUS_PLAN_READY
	case orchestrator.StatusPendingApproval:
		return commonv1.RequestStatus_REQUEST_STATUS_PENDING_APPROVAL
	case orchestrator.StatusApplying:
		return commonv1.RequestStatus_REQUEST_STATUS_APPLYING
	case orchestrator.StatusReconciling:
		return commonv1.RequestStatus_REQUEST_STATUS_RECONCILING
	case orchestrator.StatusSucceeded:
		return commonv1.RequestStatus_REQUEST_STATUS_SUCCEEDED
	case orchestrator.StatusReconcilePending:
		return commonv1.RequestStatus_REQUEST_STATUS_RECONCILE_PENDING
	case orchestrator.StatusRejected:
		return commonv1.RequestStatus_REQUEST_STATUS_REJECTED
	case orchestrator.StatusCancelled:
		return commonv1.RequestStatus_REQUEST_STATUS_CANCELLED
	case orchestrator.StatusExpired:
		return commonv1.RequestStatus_REQUEST_STATUS_EXPIRED
	case orchestrator.StatusFailedRetryable:
		return commonv1.RequestStatus_REQUEST_STATUS_FAILED_RETRYABLE
	case orchestrator.StatusFailedTerminal:
		return commonv1.RequestStatus_REQUEST_STATUS_FAILED_TERMINAL
	case orchestrator.StatusWaitingManual:
		return commonv1.RequestStatus_REQUEST_STATUS_WAITING_MANUAL
	case orchestrator.StatusBlockedPolicy:
		return commonv1.RequestStatus_REQUEST_STATUS_BLOCKED_POLICY
	case orchestrator.StatusBlockedStateHealth:
		return commonv1.RequestStatus_REQUEST_STATUS_BLOCKED_STATE_HEALTH
	case orchestrator.StatusPausedDrift:
		return commonv1.RequestStatus_REQUEST_STATUS_PAUSED_DRIFT
	}
	return commonv1.RequestStatus_REQUEST_STATUS_UNSPECIFIED
}

// requestStatusToDB inverts requestStatusToProto; "" means "filter out".
func requestStatusToDB(s commonv1.RequestStatus) string {
	switch s {
	case commonv1.RequestStatus_REQUEST_STATUS_SUBMITTED:
		return orchestrator.StatusSubmitted
	case commonv1.RequestStatus_REQUEST_STATUS_GENERATING:
		return orchestrator.StatusGenerating
	case commonv1.RequestStatus_REQUEST_STATUS_PENDING_ADMISSION:
		return orchestrator.StatusPendingAdmission
	case commonv1.RequestStatus_REQUEST_STATUS_PLANNING:
		return orchestrator.StatusPlanning
	case commonv1.RequestStatus_REQUEST_STATUS_PLAN_READY:
		return orchestrator.StatusPlanReady
	case commonv1.RequestStatus_REQUEST_STATUS_PENDING_APPROVAL:
		return orchestrator.StatusPendingApproval
	case commonv1.RequestStatus_REQUEST_STATUS_APPLYING:
		return orchestrator.StatusApplying
	case commonv1.RequestStatus_REQUEST_STATUS_RECONCILING:
		return orchestrator.StatusReconciling
	case commonv1.RequestStatus_REQUEST_STATUS_SUCCEEDED:
		return orchestrator.StatusSucceeded
	case commonv1.RequestStatus_REQUEST_STATUS_RECONCILE_PENDING:
		return orchestrator.StatusReconcilePending
	case commonv1.RequestStatus_REQUEST_STATUS_REJECTED:
		return orchestrator.StatusRejected
	case commonv1.RequestStatus_REQUEST_STATUS_CANCELLED:
		return orchestrator.StatusCancelled
	case commonv1.RequestStatus_REQUEST_STATUS_EXPIRED:
		return orchestrator.StatusExpired
	case commonv1.RequestStatus_REQUEST_STATUS_FAILED_RETRYABLE:
		return orchestrator.StatusFailedRetryable
	case commonv1.RequestStatus_REQUEST_STATUS_FAILED_TERMINAL:
		return orchestrator.StatusFailedTerminal
	case commonv1.RequestStatus_REQUEST_STATUS_WAITING_MANUAL:
		return orchestrator.StatusWaitingManual
	case commonv1.RequestStatus_REQUEST_STATUS_BLOCKED_POLICY:
		return orchestrator.StatusBlockedPolicy
	case commonv1.RequestStatus_REQUEST_STATUS_BLOCKED_STATE_HEALTH:
		return orchestrator.StatusBlockedStateHealth
	case commonv1.RequestStatus_REQUEST_STATUS_PAUSED_DRIFT:
		return orchestrator.StatusPausedDrift
	}
	return ""
}

func sourceEnumToDB(s commonv1.RequestSource) string {
	switch s {
	case commonv1.RequestSource_REQUEST_SOURCE_WEB:
		return "web"
	case commonv1.RequestSource_REQUEST_SOURCE_CLI:
		return "cli"
	case commonv1.RequestSource_REQUEST_SOURCE_CICD:
		return "cicd"
	case commonv1.RequestSource_REQUEST_SOURCE_AI:
		return "ai"
	case commonv1.RequestSource_REQUEST_SOURCE_GATEWAY:
		return "gateway"
	}
	return "web"
}

func sourceDBToProto(s string) commonv1.RequestSource {
	switch s {
	case "web":
		return commonv1.RequestSource_REQUEST_SOURCE_WEB
	case "cli":
		return commonv1.RequestSource_REQUEST_SOURCE_CLI
	case "cicd":
		return commonv1.RequestSource_REQUEST_SOURCE_CICD
	case "ai":
		return commonv1.RequestSource_REQUEST_SOURCE_AI
	case "gateway":
		return commonv1.RequestSource_REQUEST_SOURCE_GATEWAY
	}
	return commonv1.RequestSource_REQUEST_SOURCE_UNSPECIFIED
}

func artifactStatusToProto(s string) commonv1.ArtifactStatus {
	switch s {
	case "ready":
		return commonv1.ArtifactStatus_ARTIFACT_STATUS_READY
	case "expired":
		return commonv1.ArtifactStatus_ARTIFACT_STATUS_EXPIRED
	case "consumed":
		return commonv1.ArtifactStatus_ARTIFACT_STATUS_CONSUMED
	case "superseded":
		return commonv1.ArtifactStatus_ARTIFACT_STATUS_SUPERSEDED
	}
	return commonv1.ArtifactStatus_ARTIFACT_STATUS_UNSPECIFIED
}

func approvalRunStatusToProto(s string) commonv1.ApprovalRunStatus {
	switch s {
	case "pending":
		return commonv1.ApprovalRunStatus_APPROVAL_RUN_STATUS_PENDING
	case "approved":
		return commonv1.ApprovalRunStatus_APPROVAL_RUN_STATUS_APPROVED
	case "rejected":
		return commonv1.ApprovalRunStatus_APPROVAL_RUN_STATUS_REJECTED
	case "expired":
		return commonv1.ApprovalRunStatus_APPROVAL_RUN_STATUS_EXPIRED
	}
	return commonv1.ApprovalRunStatus_APPROVAL_RUN_STATUS_UNSPECIFIED
}

func approvalGateFromDB(s string) commonv1.ApprovalGate {
	switch s {
	case "pre_plan":
		return commonv1.ApprovalGate_APPROVAL_GATE_PRE_PLAN
	case "pre_apply":
		return commonv1.ApprovalGate_APPROVAL_GATE_PRE_APPLY
	case "break_glass_retroactive":
		return commonv1.ApprovalGate_APPROVAL_GATE_BREAK_GLASS_RETROACTIVE
	}
	return commonv1.ApprovalGate_APPROVAL_GATE_UNSPECIFIED
}

func approvalGateToDB(g commonv1.ApprovalGate) string {
	switch g {
	case commonv1.ApprovalGate_APPROVAL_GATE_PRE_PLAN:
		return "pre_plan"
	case commonv1.ApprovalGate_APPROVAL_GATE_PRE_APPLY:
		return "pre_apply"
	case commonv1.ApprovalGate_APPROVAL_GATE_BREAK_GLASS_RETROACTIVE:
		return "break_glass_retroactive"
	}
	return ""
}

func nodeModeToProto(s string) commonv1.ApprovalNodeMode {
	switch s {
	case "any":
		return commonv1.ApprovalNodeMode_APPROVAL_NODE_MODE_ANY
	case "all":
		return commonv1.ApprovalNodeMode_APPROVAL_NODE_MODE_ALL
	case "majority":
		return commonv1.ApprovalNodeMode_APPROVAL_NODE_MODE_MAJORITY
	case "quorum":
		return commonv1.ApprovalNodeMode_APPROVAL_NODE_MODE_QUORUM
	}
	return commonv1.ApprovalNodeMode_APPROVAL_NODE_MODE_UNSPECIFIED
}

func nodeStatusToProto(s string) commonv1.ApprovalNodeStatus {
	switch s {
	case "pending":
		return commonv1.ApprovalNodeStatus_APPROVAL_NODE_STATUS_PENDING
	case "approved":
		return commonv1.ApprovalNodeStatus_APPROVAL_NODE_STATUS_APPROVED
	case "rejected":
		return commonv1.ApprovalNodeStatus_APPROVAL_NODE_STATUS_REJECTED
	case "skipped":
		return commonv1.ApprovalNodeStatus_APPROVAL_NODE_STATUS_SKIPPED
	case "timeout":
		return commonv1.ApprovalNodeStatus_APPROVAL_NODE_STATUS_TIMEOUT
	}
	return commonv1.ApprovalNodeStatus_APPROVAL_NODE_STATUS_UNSPECIFIED
}

func decisionToProto(s string) commonv1.ApprovalDecision {
	switch s {
	case "approved":
		return commonv1.ApprovalDecision_APPROVAL_DECISION_APPROVED
	case "rejected":
		return commonv1.ApprovalDecision_APPROVAL_DECISION_REJECTED
	}
	return commonv1.ApprovalDecision_APPROVAL_DECISION_UNSPECIFIED
}

func actorTypeToProto(s string) commonv1.ActorType {
	switch s {
	case "human":
		return commonv1.ActorType_ACTOR_TYPE_HUMAN
	case "ai":
		return commonv1.ActorType_ACTOR_TYPE_AI
	case "system":
		return commonv1.ActorType_ACTOR_TYPE_SYSTEM
	}
	return commonv1.ActorType_ACTOR_TYPE_UNSPECIFIED
}

// ============================================================
// Helpers: misc
// ============================================================

// parseSnowflake parses a proto string id into int64, returning a structured
// INVALID_ARGUMENT error on failure.
func parseSnowflake(field, v string) (int64, error) {
	if v == "" {
		return 0, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"%s is required", field)
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"%s must be a numeric snowflake id, got %q", field, v)
	}
	return id, nil
}

// clientMessage formats an error message bound for the CLIENT (toast / banner
// copy) and scrubs local absolute paths from it, the same way timeline events
// are scrubbed. Pipeline / terramate errors embed host filesystem layout
// (worktree dirs, tool paths); the server log keeps the raw text — pass the
// formatted message through this before handing it to pkgerrors.New.
func clientMessage(format string, args ...any) string {
	// ScrubPaths lives in internal/errors (the transport-boundary package);
	// the WrapInterceptor exit scrubs everything anyway — pre-scrubbing here
	// exists only so the raw message can be logged first at the call sites.
	return pkgerrors.ScrubPaths(fmt.Sprintf(format, args...))
}

// notFoundOrInternal maps a pgx.ErrNoRows to NOT_FOUND and anything else to
// INTERNAL. entity is the human label; id is the caller-provided id.
func notFoundOrInternal(entity, id string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_REQUEST_NOT_FOUND, connect.CodeNotFound,
			"%s %q not found", entity, id)
	}
	return pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
		"load %s %q: %v", entity, id, err)
}

// mapApprovalErr converts orchestrator approval errors into structured codes.
func mapApprovalErr(err error) error {
	if errors.Is(err, orchestrator.ErrNotPendingApproval) {
		return pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_ILLEGAL_STATE_TRANSITION, connect.CodeFailedPrecondition,
			"%v", err)
	}
	return pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
		"approval decision: %v", err)
}

// buildIdempotencyKey computes sha256(subject || catalog || form_hash || day)
// per P1-5. Day buckets to UTC midnight so a replay within the same UTC day
// returns the original request.
func buildIdempotencyKey(subject, catalogItemID, formHash string) string {
	day := time.Now().UTC().Format("2006-01-02")
	h := sha256.Sum256([]byte(subject + "|" + catalogItemID + "|" + formHash + "|" + day))
	return hex.EncodeToString(h[:])
}

// encodeFormValues marshals the proto map and computes its sha256 hash.
func encodeFormValues(m map[string]string) ([]byte, string, error) {
	if m == nil {
		m = map[string]string{}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(b)
	return b, hex.EncodeToString(sum[:]), nil
}

// scrubbedPlaceholder is what migration 025 wrote over the plaintext
// sensitive values of requests stored before sealing existed.
const scrubbedPlaceholder = "<scrubbed>"

// redactSealedFormValues blanks every form value that must not leave the
// server: sealed envelopes (D51: the API never echoes ciphertext) and the
// migration-025 placeholder that replaced older plaintext. Ordinary values
// (including empty strings) pass through. The input map is not mutated.
func redactSealedFormValues(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if secrets.IsSealed(v) || v == scrubbedPlaceholder {
			out[k] = ""
			continue
		}
		out[k] = v
	}
	return out
}

// sealSensitiveFormValues returns a COPY of formValues in which the value of
// every contract-sensitive variable is replaced by its sealed envelope (D51:
// values are sealed before they are persisted). The caller computes form_hash
// from the ORIGINAL map BEFORE calling this — idempotency stays
// plaintext-based.
//
// Rules:
//   - sensitive + non-empty + not already sealed → box.Seal(varName, value)
//   - sensitive + empty → left empty (nothing to seal)
//   - sensitive + already sealed → left as-is (no double sealing)
//   - anything else → verbatim
//
// A filled sensitive value with a nil box, or an unparseable contract,
// returns an ERROR: the caller must never fall back to persisting plaintext.
func sealSensitiveFormValues(
	contractJSON []byte,
	formValues map[string]string,
	box *secrets.Box,
) (map[string]string, error) {
	var contract registry.Contract
	if err := json.Unmarshal(contractJSON, &contract); err != nil {
		return nil, fmt.Errorf("seal form values: parse variables contract: %w", err)
	}
	out := make(map[string]string, len(formValues))
	for k, v := range formValues {
		out[k] = v
	}
	for _, v := range contract.Variables {
		if !v.Sensitive || v.Name == "" {
			continue
		}
		val, ok := out[v.Name]
		if !ok || val == "" || secrets.IsSealed(val) {
			continue
		}
		if box == nil {
			return nil, fmt.Errorf(
				"seal form values: sensitive variable %q has a plaintext value but no secret box is wired — refusing to persist plaintext", v.Name)
		}
		sealed, err := box.Seal(v.Name, val)
		if err != nil {
			return nil, fmt.Errorf("seal form values: seal variable %q: %w", v.Name, err)
		}
		out[v.Name] = sealed
	}
	return out, nil
}

// correlationIDFrom reads the correlation id from ctx (set by the Connect
// Auth interceptor via events.WithCorrelationID). Falls back to "" when no
// correlation id is in flight (the DB default is "").
func correlationIDFrom(ctx context.Context) string {
	return events.CorrelationIDFromContext(ctx)
}

// parsePageToken parses an opaque offset-based cursor. "" → 0.
func parsePageToken(t string) int {
	if t == "" {
		return 0
	}
	n, err := strconv.Atoi(t)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// derefStr returns *s or "".
func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// FormatTimeUTC formats a time for proto string fields.
func FormatTimeUTC(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

// DestroyStack destroys a deployed stack's cloud resources from the UI
// (W17, manual §7 platform-ization): checks out the infra-repo main into a
// scratch worktree, runs terraform destroy in the stack dir with the same
// credential injection as apply, then removes the stack row from the
// inventory. Dependent stacks must be destroyed first — the terraform
// destroy itself surfaces the dependency violation from the cloud side.
func (h *LifecycleHandler) DestroyStack(
	ctx context.Context,
	req *connect.Request[lifecyclev1.DestroyStackRequest],
) (*connect.Response[lifecyclev1.DestroyStackResponse], error) {
	in := req.Msg
	stackID, err := parseSnowflake("stack_id", in.StackId)
	if err != nil {
		return nil, err
	}
	// 1. Load the stack row (repo path + owning team + catalog item).
	var repoPath, stackEnv, stackComponent string
	var ownerTeamID int64
	var catalogItemID int64
	err = h.pool.QueryRow(ctx,
		`SELECT repo_path, owner_team_id, catalog_item_id, env, component FROM stacks WHERE id = $1`, stackID).
		Scan(&repoPath, &ownerTeamID, &catalogItemID, &stackEnv, &stackComponent)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_REQUEST_NOT_FOUND, connect.CodeNotFound,
			"资源栈 %q 不存在或已销毁", in.StackId)
	}

	// W18 dependency gate: block the destroy while DEPLOYED downstream
	// stacks still reference this stack's module (module_dependencies).
	// The cloud would otherwise reject mid-destroy with a long-hanging
	// DependencyViolation; the gate names the stacks to destroy first.
	downstream, derr := h.pool.Query(ctx, `
		SELECT DISTINCT st.component || '(' || st.env || ')'
		FROM catalog_items ci_this
		JOIN module_versions mv_this ON mv_this.id = ci_this.module_version_id
		JOIN modules m_this          ON m_this.id = mv_this.module_id
		JOIN module_dependencies md  ON md.depends_on_module = m_this.name
		JOIN module_versions mv_dep  ON mv_dep.id = md.module_version_id
		JOIN catalog_items ci_dep    ON ci_dep.module_version_id = mv_dep.id
		JOIN stacks st               ON st.catalog_item_id = ci_dep.id AND st.env = $2
		WHERE ci_this.id = $1`, catalogItemID, stackEnv)
	if derr != nil {
		// The dependency gate fails OPEN on a lookup error (a destroy still
		// proceeds; the cloud enforces real dependencies) — but silently
		// skipping a safety gate deserves a log line.
		log.Printf("[destroy] stack %d: dependency gate query failed, proceeding without it: %v", stackID, derr)
	} else {
		var blockers []string
		for downstream.Next() {
			var b string
			if downstream.Scan(&b) == nil {
				blockers = append(blockers, b)
			}
		}
		downstream.Close()
		if len(blockers) > 0 {
			return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeFailedPrecondition,
				"存在下游依赖资源，请先销毁：%s（它们引用了本资源的输出）", strings.Join(blockers, "、"))
		}
	}

	// W30 (agent-found C5): API-level high-risk confirmation. The caller must
	// echo the component name — the same token the UI's typed-name modal
	// collects — so a bare scripted call can no longer destroy a stack.
	if in.ConfirmComponent == "" {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeFailedPrecondition,
			"高危操作：请提供 confirm_component（须等于组件名 %q）后重试", stackComponent)
	}
	if in.ConfirmComponent != stackComponent {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeFailedPrecondition,
			"confirm_component %q 与组件名 %q 不一致，已拒绝销毁", in.ConfirmComponent, stackComponent)
	}

	// The dependency gate runs first: it needs only the database, so a caller
	// learns which stacks to destroy first before anything about this node.
	if h.destroyRunner == nil || h.destroyRepo == nil || h.planCtxRes == nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeFailedPrecondition,
			"destroy is not configured on this node")
	}

	// 2. Resolve cloud credentials (same path as plan/apply).
	pctx, err := h.planCtxRes.ResolvePlanCtx(ctx, orchestrator.Request{
		CatalogItemID: catalogItemID,
		TeamID:        ownerTeamID,
	})
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"resolve credentials: %v", err)
	}

	// 3. Scratch worktree of infra-repo main.
	name := fmt.Sprintf("destroy-%d", stackID)
	root, err := h.destroyRepo.PrepareMainWorktree(ctx, name)
	if err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"prepare worktree: %v", err)
	}
	defer h.destroyRepo.RemoveMainWorktree(ctx, root)

	// 4. terraform destroy in the stack dir (scoped to the single stack —
	// terramate run from the stack dir visits exactly this stack).
	stackDir := filepath.Join(root, filepath.FromSlash(repoPath))
	out, err := h.destroyRunner.RunDestroy(ctx, stackDir, pctx)
	output := ""
	if out != nil {
		output = out.Stdout
		if len(output) > 4000 {
			output = output[len(output)-4000:]
		}
	}
	if err != nil {
		// Server log keeps the raw error + output tail (real paths aid
		// diagnosis); the client toast gets the scrubbed copy.
		log.Printf("[destroy] stack %d failed: %v | tail: %s", stackID, err, lastLines(output, 12))
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"%s", clientMessage("terraform destroy failed: %v | tail: %s", err, lastLines(output, 12)))
	}

	// 5. Remove the stack row (inventory no longer shows it).
	if _, err := h.pool.Exec(ctx, `DELETE FROM stacks WHERE id = $1`, stackID); err != nil {
		return nil, pkgerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"destroy succeeded but removing the stack row failed: %v", err)
	}

	// 6. Remove the stack directory from the infra-repo main (industry
	// practice: destroyed stack config leaves the orchestration repo so
	// terramate stops discovering it). Best-effort — a failure here must
	// not fail the already-completed destroy; the orphan dir is harmless
	// until the next request's codegen overwrites the path.
	if remote := h.destroyRepo.InfraRemoteURL(ctx); remote != "" {
		if err := h.destroyRepo.RemoveStackDirFromMain(ctx, repoPath, remote,
			fmt.Sprintf("destroy stack %s (W18)", repoPath)); err != nil {
			log.Printf("[destroy] stack %d: cloud resources destroyed, but removing %q from infra main failed: %v",
				stackID, repoPath, err)
		}
	}
	return connect.NewResponse(&lifecyclev1.DestroyStackResponse{
		StackId: in.StackId,
		Output:  output,
	}), nil
}

// lastLines returns the last n non-empty lines of s (compact error context).
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// migrationStatusToProto maps the DB string to the proto enum.
func migrationStatusToProto(s string) commonv1.StackMigrationStatus {
	switch s {
	case "stable":
		return commonv1.StackMigrationStatus_STACK_MIGRATION_STATUS_STABLE
	case "migration_pending":
		return commonv1.StackMigrationStatus_STACK_MIGRATION_STATUS_MIGRATION_PENDING
	case "migrating":
		return commonv1.StackMigrationStatus_STACK_MIGRATION_STATUS_MIGRATING
	case "deprecated":
		return commonv1.StackMigrationStatus_STACK_MIGRATION_STATUS_DEPRECATED
	default:
		return commonv1.StackMigrationStatus_STACK_MIGRATION_STATUS_UNSPECIFIED
	}
}
