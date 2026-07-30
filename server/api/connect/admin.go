// Package connect — admin.go implements AdminServiceHandler.
//
// This is the unified Admin surface (spec/21 + spec/22), replacing the old
// gin REST endpoints in api/http/admin.go that bypassed RBAC/Audit. All 12
// RPCs run through the Connect interceptor chain (Auth + RBAC + Audit +
// RateLimit) — see internal/server/connect.go.
//
// Credential plaintext (`secret`) enters ONLY on CreateCredentialRequest and
// is encrypted before any DB write. List/Get/Test responses carry has_secret
// instead. See docs/06 §4a + spec/21.

package connect

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xuanwu-labs/selfservice-iac/server/core/audit"
	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/auth"
	platformerrors "github.com/xuanwu-labs/selfservice-iac/server/internal/errors"
	adminv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/admin"
	adminv1connect "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/admin/adminv1connect"
	commonv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/common"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
)

// Compile-time check.
var _ adminv1connect.AdminServiceHandler = (*AdminHandler)(nil)

// AdminHandler implements AdminService. It composes CredentialsRepo +
// ModuleSourceRepo and a raw pool for the smaller state_backends / workspaces
// / teams paths (which are simple enough that dedicated repos would be
// overkill for MVP).
type AdminHandler struct {
	adminv1connect.UnimplementedAdminServiceHandler

	pool   *pgxpool.Pool
	creds  *repo.CredentialsRepo
	srcs   *repo.ModuleSourceRepo
	audit  *audit.AuditLogger
}

// NewAdminHandler constructs an AdminHandler. creds/srcs may be nil only in
// tests that exercise a subset of RPCs; production wiring MUST pass both.
func NewAdminHandler(
	pool *pgxpool.Pool,
	creds *repo.CredentialsRepo,
	srcs *repo.ModuleSourceRepo,
	auditLog *audit.AuditLogger,
) *AdminHandler {
	return &AdminHandler{pool: pool, creds: creds, srcs: srcs, audit: auditLog}
}

// errInternal is the generic wrap for unexpected DB errors. The detail is
// logged server-side; the client sees only the structured Connect error.
func errInternal(format string, a ...any) error {
	return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal, format, a...)
}

func invalidArg(format string, a ...any) error {
	return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_UNSPECIFIED, connect.CodeInvalidArgument, format, a...)
}

func notFound(format string, a ...any) error {
	return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_UNSPECIFIED, connect.CodeNotFound, format, a...)
}

func alreadyExists(format string, a ...any) error {
	return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_UNSPECIFIED, connect.CodeAlreadyExists, format, a...)
}

func failedPrecondition(format string, a ...any) error {
	return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_UNSPECIFIED, connect.CodeFailedPrecondition, format, a...)
}

// ============================================================
// Credentials RPCs
// ============================================================

// CreateCredential inserts a new credential. The plaintext secret is
// encrypted via the SecretStore before any DB write; the response carries
// has_secret=true and never the plaintext.
func (h *AdminHandler) CreateCredential(
	ctx context.Context,
	req *connect.Request[adminv1.CreateCredentialRequest],
) (*connect.Response[adminv1.CreateCredentialResponse], error) {
	in := req.Msg
	if h.creds == nil {
		return nil, errInternal("credentials repo not configured")
	}
	if err := validateCreateCredential(in); err != nil {
		return nil, err
	}
	created, err := h.creds.Create(ctx, repo.CreateParams{
		Kind:           in.Kind,
		Name:           in.Name,
		CredentialType: in.CredentialType,
		TargetHost:     in.TargetHost,
		Username:       in.Username,
		Secret:         in.Secret,
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, alreadyExists("credential (kind=%s, name=%s) already exists", in.Kind, in.Name)
		}
		return nil, errInternal("create credential: %v", err)
	}
	h.auditLog(ctx, "adminv1.credentials.write", "create "+in.Kind+"/"+in.Name)
	return connect.NewResponse(&adminv1.CreateCredentialResponse{
		Credential: credentialToProto(created),
	}), nil
}

// ListCredentials returns credentials, optionally filtered by kind. Plaintext
// is never included; each row carries has_secret.
func (h *AdminHandler) ListCredentials(
	ctx context.Context,
	req *connect.Request[adminv1.ListCredentialsRequest],
) (*connect.Response[adminv1.ListCredentialsResponse], error) {
	if h.creds == nil {
		return nil, errInternal("credentials repo not configured")
	}
	items, err := h.creds.List(ctx, req.Msg.Kind)
	if err != nil {
		return nil, errInternal("list credentials: %v", err)
	}
	out := make([]*adminv1.Credential, 0, len(items))
	for _, c := range items {
		out = append(out, credentialToProto(c))
	}
	return connect.NewResponse(&adminv1.ListCredentialsResponse{Items: out}), nil
}

// DeleteCredential removes a credential if it is not referenced by any
// state_backends / workspaces / modules / module_sources row.
func (h *AdminHandler) DeleteCredential(
	ctx context.Context,
	req *connect.Request[adminv1.DeleteCredentialRequest],
) (*connect.Response[adminv1.DeleteCredentialResponse], error) {
	if h.creds == nil {
		return nil, errInternal("credentials repo not configured")
	}
	id, err := parseID(req.Msg.Id, "id")
	if err != nil {
		return nil, err
	}
	n, err := h.creds.CountReferences(ctx, id)
	if err != nil {
		return nil, errInternal("count credential references: %v", err)
	}
	if n > 0 {
		return nil, failedPrecondition("credential is referenced by %d state backend(s)/workspace(s)/module(s); remove the reference(s) first", n)
	}
	if err := h.creds.Delete(ctx, id); err != nil {
		if errors.Is(err, repo.ErrCredentialNotFound) {
			return nil, notFound("credential %s not found", req.Msg.Id)
		}
		return nil, errInternal("delete credential: %v", err)
	}
	h.auditLog(ctx, "adminv1.credentials.write", "delete id="+req.Msg.Id)
	return connect.NewResponse(&adminv1.DeleteCredentialResponse{}), nil
}

// TestCredential runs a real probe (git ls-remote for git creds, S3 HeadBucket
// for state creds) using the decrypted secret. The 10s timeout prevents a
// malicious target URL from hanging the handler.
func (h *AdminHandler) TestCredential(
	ctx context.Context,
	req *connect.Request[adminv1.TestCredentialRequest],
) (*connect.Response[adminv1.TestCredentialResponse], error) {
	if h.creds == nil {
		return nil, errInternal("credentials repo not configured")
	}
	id, err := parseID(req.Msg.Id, "id")
	if err != nil {
		return nil, err
	}
	c, err := h.creds.Get(ctx, id)
	if err != nil {
		if errors.Is(err, repo.ErrCredentialNotFound) {
			return nil, notFound("credential %s not found", req.Msg.Id)
		}
		return nil, errInternal("get credential: %v", err)
	}
	if !c.HasSecret {
		return nil, invalidArg("credential has no secret stored")
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	start := time.Now()
	var ok bool
	var msg string
	switch c.Kind {
	case repo.CredentialKindGit:
		ok, msg = testGitCredential(ctx, h.creds, id)
	case repo.CredentialKindState:
		ok, msg = testStateCredential(ctx, h.creds, id)
	default:
		return nil, invalidArg("test not implemented for kind=%s (Phase 2)", c.Kind)
	}
	if ok {
		// Best-effort: update last_used_at; ignore error (UI cosmetic field).
		_ = h.creds.TouchLastUsed(ctx, id)
	}
	return connect.NewResponse(&adminv1.TestCredentialResponse{
		Ok: ok, Message: msg, LatencyMs: int32(time.Since(start).Milliseconds()),
	}), nil
}

// ============================================================
// State Backends RPCs
// ============================================================

// SaveStateBackend upserts a state_backends row. Enforces the
// access_style↔credential_id contract: aksk requires a credential_id;
// oidc/anonymous forbids one.
func (h *AdminHandler) SaveStateBackend(
	ctx context.Context,
	req *connect.Request[adminv1.SaveStateBackendRequest],
) (*connect.Response[adminv1.SaveStateBackendResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	in := req.Msg
	if err := validateStateBackend(in); err != nil {
		return nil, err
	}
	var credID *int64
	if in.CredentialId != "" {
		v, err := parseID(in.CredentialId, "credential_id")
		if err != nil {
			return nil, err
		}
		credID = &v
	}

	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return nil, errInternal("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if in.IsDefault {
		// Singleton default invariant.
		if _, err := tx.Exec(ctx, `UPDATE state_backends SET is_default = FALSE`); err != nil {
			return nil, errInternal("clear defaults: %v", err)
		}
	}

	var row stateBackendRow
	if in.Id == "" {
		id := utils.GenerateID()
		const q = `INSERT INTO state_backends
		    (id, name, kind, bucket, region, endpoint, encrypt, lock_table, access_style, credential_id, is_default)
		    VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		    RETURNING id, name, kind, bucket, region, endpoint, encrypt, lock_table, access_style, credential_id, is_default, created_at`
		err = tx.QueryRow(ctx, q, id, in.Name, in.Kind, in.Bucket, in.Region, in.Endpoint,
			in.Encrypt, in.LockTable, in.AccessStyle, credID, in.IsDefault).Scan(
			&row.ID, &row.Name, &row.Kind, &row.Bucket, &row.Region, &row.Endpoint,
			&row.Encrypt, &row.LockTable, &row.AccessStyle, &row.CredentialID, &row.IsDefault, &row.CreatedAt)
	} else {
		id, err := parseID(in.Id, "id")
		if err != nil {
			return nil, err
		}
		const q = `UPDATE state_backends SET
		    name=$2, kind=$3, bucket=$4, region=$5, endpoint=$6, encrypt=$7,
		    lock_table=$8, access_style=$9, credential_id=$10, is_default=$11
		    WHERE id=$1
		    RETURNING id, name, kind, bucket, region, endpoint, encrypt, lock_table, access_style, credential_id, is_default, created_at`
		err = tx.QueryRow(ctx, q, id, in.Name, in.Kind, in.Bucket, in.Region, in.Endpoint,
			in.Encrypt, in.LockTable, in.AccessStyle, credID, in.IsDefault).Scan(
			&row.ID, &row.Name, &row.Kind, &row.Bucket, &row.Region, &row.Endpoint,
			&row.Encrypt, &row.LockTable, &row.AccessStyle, &row.CredentialID, &row.IsDefault, &row.CreatedAt)
	}
	if err != nil {
		if isUniqueViolation(err) {
			// 23505 fires for: (a) duplicate name (no unique index on name
			// today, but defensive), or (b) concurrent "set default" race
			// caught by uq_state_backends_single_default.
			if in.IsDefault {
				return nil, alreadyExists("another state backend was set as default concurrently; retry")
			}
			return nil, alreadyExists("state backend name %q already exists", in.Name)
		}
		return nil, errInternal("save state backend: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errInternal("commit: %v", err)
	}

	// Denormalize credential name for the UI.
	credName, _ := h.lookupCredentialName(ctx, row.CredentialID)
	h.auditLog(ctx, "adminv1.backends.write", "save state backend "+in.Name)
	return connect.NewResponse(&adminv1.SaveStateBackendResponse{
		StateBackend: stateBackendToProto(row, credName),
	}), nil
}

// ListStateBackends returns all state backends, default first.
func (h *AdminHandler) ListStateBackends(
	ctx context.Context,
	_ *connect.Request[adminv1.ListStateBackendsRequest],
) (*connect.Response[adminv1.ListStateBackendsResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	rows, err := h.pool.Query(ctx,
		`SELECT id, name, kind, bucket, region, endpoint, encrypt, lock_table, access_style, credential_id, is_default, created_at
		 FROM state_backends ORDER BY is_default DESC, name ASC`)
	if err != nil {
		return nil, errInternal("list state backends: %v", err)
	}
	defer rows.Close()
	out := []*adminv1.StateBackend{}
	for rows.Next() {
		var r stateBackendRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Kind, &r.Bucket, &r.Region, &r.Endpoint,
			&r.Encrypt, &r.LockTable, &r.AccessStyle, &r.CredentialID, &r.IsDefault, &r.CreatedAt); err != nil {
			return nil, errInternal("scan: %v", err)
		}
		credName, _ := h.lookupCredentialName(ctx, r.CredentialID)
		out = append(out, stateBackendToProto(r, credName))
	}
	return connect.NewResponse(&adminv1.ListStateBackendsResponse{Items: out}), nil
}

// DeleteStateBackend removes a state backend by id. Deleting the default is
// refused (operator must first promote another row).
func (h *AdminHandler) DeleteStateBackend(
	ctx context.Context,
	req *connect.Request[adminv1.DeleteStateBackendRequest],
) (*connect.Response[adminv1.DeleteStateBackendResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	id, err := parseID(req.Msg.Id, "id")
	if err != nil {
		return nil, err
	}
	var isDefault bool
	err = h.pool.QueryRow(ctx, `SELECT is_default FROM state_backends WHERE id=$1`, id).Scan(&isDefault)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, notFound("state backend %s not found", req.Msg.Id)
		}
		return nil, errInternal("lookup: %v", err)
	}
	if isDefault {
		return nil, failedPrecondition("cannot delete the default state backend; promote another first")
	}
	tag, err := h.pool.Exec(ctx, `DELETE FROM state_backends WHERE id=$1`, id)
	if err != nil {
		return nil, errInternal("delete: %v", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, notFound("state backend %s not found", req.Msg.Id)
	}
	h.auditLog(ctx, "adminv1.backends.write", "delete state backend id="+req.Msg.Id)
	return connect.NewResponse(&adminv1.DeleteStateBackendResponse{}), nil
}

// ============================================================
// Module Sources RPCs
// ============================================================

func (h *AdminHandler) SaveModuleSource(
	ctx context.Context,
	req *connect.Request[adminv1.SaveModuleSourceRequest],
) (*connect.Response[adminv1.SaveModuleSourceResponse], error) {
	if h.srcs == nil {
		return nil, errInternal("module source repo not configured")
	}
	in := req.Msg
	if in.Name == "" || in.GitUrl == "" {
		return nil, invalidArg("name and git_url are required")
	}
	var credID *int64
	if in.CredentialId != "" {
		v, err := parseID(in.CredentialId, "credential_id")
		if err != nil {
			return nil, err
		}
		credID = &v
	}
	branch := in.DefaultBranch
	if branch == "" {
		branch = "main"
	}
	var id int64
	if in.Id != "" {
		v, err := parseID(in.Id, "id")
		if err != nil {
			return nil, err
		}
		id = v
	}
	ms, err := h.srcs.Upsert(ctx, repo.UpsertParams{
		ID:            id,
		Name:          in.Name,
		GitURL:        in.GitUrl,
		DefaultBranch: branch,
		CredentialID:  credID,
		IsDefault:     in.IsDefault,
	})
	if err != nil {
		if isUniqueViolation(err) {
			// 23505 fires for two cases: (a) duplicate git_url, or (b) a
			// concurrent "set default" call that raced ours at the partial
			// unique index uq_module_sources_single_default. Distinguish by
			// IsDefault — if we were trying to set default, the race is the
			// more likely cause.
			if in.IsDefault {
				return nil, alreadyExists("another module source was set as default concurrently; retry")
			}
			return nil, alreadyExists("module source git_url %q already exists", in.GitUrl)
		}
		if errors.Is(err, repo.ErrModuleSourceNotFound) {
			return nil, notFound("module source %s not found", in.Id)
		}
		return nil, errInternal("save module source: %v", err)
	}
	credName, _ := h.lookupCredentialName(ctx, ms.CredentialID)
	h.auditLog(ctx, "adminv1.sources.write", "save module source "+in.Name)
	return connect.NewResponse(&adminv1.SaveModuleSourceResponse{
		ModuleSource: moduleSourceToProto(ms, credName),
	}), nil
}

func (h *AdminHandler) ListModuleSources(
	ctx context.Context,
	_ *connect.Request[adminv1.ListModuleSourcesRequest],
) (*connect.Response[adminv1.ListModuleSourcesResponse], error) {
	if h.srcs == nil {
		return nil, errInternal("module source repo not configured")
	}
	items, err := h.srcs.List(ctx)
	if err != nil {
		return nil, errInternal("list module sources: %v", err)
	}
	out := make([]*adminv1.ModuleSource, 0, len(items))
	for _, ms := range items {
		credName, _ := h.lookupCredentialName(ctx, ms.CredentialID)
		out = append(out, moduleSourceToProto(ms, credName))
	}
	return connect.NewResponse(&adminv1.ListModuleSourcesResponse{Items: out}), nil
}

// ============================================================
// Workspaces (infra-repo) RPCs
// ============================================================

// SaveWorkspace upserts the singleton workspace row (id=1) holding the
// infra-repo URL + clone credential. The credential_id replaces reliance on
// env AETHER_GITEA_TOKEN.
func (h *AdminHandler) SaveWorkspace(
	ctx context.Context,
	req *connect.Request[adminv1.SaveWorkspaceRequest],
) (*connect.Response[adminv1.SaveWorkspaceResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	in := req.Msg
	if in.RemoteUrl == "" {
		return nil, invalidArg("remote_url is required")
	}
	name := in.Name
	if name == "" {
		name = "infra"
	}
	branch := in.DefaultBranch
	if branch == "" {
		branch = "main"
	}
	var credID *int64
	if in.CredentialId != "" {
		v, err := parseID(in.CredentialId, "credential_id")
		if err != nil {
			return nil, err
		}
		credID = &v
	}

	var row workspaceRow
	// Upsert on id=1 (singleton). Phase 1 supports a single infra-repo.
	const q = `INSERT INTO workspaces (id, name, remote_url, default_branch, credential_id)
	    VALUES (1, $1, $2, $3, $4)
	    ON CONFLICT (id) DO UPDATE SET
	        name=EXCLUDED.name, remote_url=EXCLUDED.remote_url,
	        default_branch=EXCLUDED.default_branch, credential_id=EXCLUDED.credential_id
	    RETURNING id, name, remote_url, default_branch, credential_id, created_at`
	err := h.pool.QueryRow(ctx, q, name, in.RemoteUrl, branch, credID).Scan(
		&row.ID, &row.Name, &row.RemoteURL, &row.DefaultBranch, &row.CredentialID, &row.CreatedAt)
	if err != nil {
		return nil, errInternal("save workspace: %v", err)
	}
	credName, _ := h.lookupCredentialName(ctx, row.CredentialID)
	h.auditLog(ctx, "adminv1.workspace.write", "save workspace "+name)
	return connect.NewResponse(&adminv1.SaveWorkspaceResponse{
		Workspace: workspaceToProto(row, credName),
	}), nil
}

// ============================================================
// Teams RPCs
// ============================================================

// CreateTeam inserts a team. kind defaults to 'business' if empty.
func (h *AdminHandler) CreateTeam(
	ctx context.Context,
	req *connect.Request[adminv1.CreateTeamRequest],
) (*connect.Response[adminv1.CreateTeamResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	in := req.Msg
	if in.Name == "" || in.Slug == "" {
		return nil, invalidArg("name and slug are required")
	}
	kind := in.Kind
	if kind == "" {
		kind = "business"
	}
	const q = `INSERT INTO teams (id, name, slug, kind, status, tags_json, policy_json)
	    VALUES ($1, $2, $3, $4, 'active', '{}', '{}')
	    RETURNING id, name, slug, kind, status`
	var t teamRow
	id := utils.GenerateID()
	err := h.pool.QueryRow(ctx, q, id, in.Name, in.Slug, kind).Scan(
		&t.ID, &t.Name, &t.Slug, &t.Kind, &t.Status)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, alreadyExists("team slug %q already exists", in.Slug)
		}
		return nil, errInternal("create team: %v", err)
	}
	h.auditLog(ctx, "adminv1.teams.write", "create team "+in.Slug)
	return connect.NewResponse(&adminv1.CreateTeamResponse{Team: teamToProto(t)}), nil
}

// ListTeams returns all non-deleted teams.
func (h *AdminHandler) ListTeams(
	ctx context.Context,
	_ *connect.Request[adminv1.ListTeamsRequest],
) (*connect.Response[adminv1.ListTeamsResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	rows, err := h.pool.Query(ctx,
		`SELECT id, name, slug, kind, status FROM teams WHERE deleted_at IS NULL ORDER BY name`)
	if err != nil {
		return nil, errInternal("list teams: %v", err)
	}
	defer rows.Close()
	out := []*adminv1.Team{}
	for rows.Next() {
		var t teamRow
		if err := rows.Scan(&t.ID, &t.Name, &t.Slug, &t.Kind, &t.Status); err != nil {
			return nil, errInternal("scan team: %v", err)
		}
		out = append(out, teamToProto(t))
	}
	return connect.NewResponse(&adminv1.ListTeamsResponse{Items: out}), nil
}

// ============================================================
// Helpers
// ============================================================

func validateCreateCredential(in *adminv1.CreateCredentialRequest) error {
	if in.Kind != repo.CredentialKindGit && in.Kind != repo.CredentialKindState {
		return invalidArg("kind must be 'git' or 'state' (cloud/registry is Phase 2)")
	}
	if in.Name == "" {
		return invalidArg("name is required")
	}
	if in.Secret == "" {
		return invalidArg("secret is required")
	}
	switch in.Kind {
	case repo.CredentialKindGit:
		if in.CredentialType != "https_token" && in.CredentialType != "ssh_key" {
			return invalidArg("git credential_type must be https_token|ssh_key")
		}
	case repo.CredentialKindState:
		if in.CredentialType != "aksk" {
			return invalidArg("state credential_type must be aksk")
		}
		if in.Username == "" {
			return invalidArg("state credential requires username (Access Key)")
		}
	}
	return nil
}

func validateStateBackend(in *adminv1.SaveStateBackendRequest) error {
	if in.Name == "" {
		return invalidArg("name is required")
	}
	if in.Kind != "s3" && in.Kind != "oss" && in.Kind != "local" {
		return invalidArg("kind must be s3|oss|local")
	}
	if in.Bucket == "" {
		return invalidArg("bucket is required")
	}
	switch in.AccessStyle {
	case "":
		// Default to oidc for backward compat.
	case "oidc", "anonymous":
		if in.CredentialId != "" {
			return invalidArg("access_style=%s must NOT set credential_id", in.AccessStyle)
		}
	case "aksk":
		if in.CredentialId == "" {
			return invalidArg("access_style=aksk requires credential_id")
		}
	default:
		return invalidArg("access_style must be oidc|aksk|anonymous")
	}
	return nil
}

// isUniqueViolation returns true for pg error code 23505 (unique_violation).
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return false
}

func parseID(s, field string) (int64, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, invalidArg("%s must be a numeric snowflake ID, got %q", field, s)
	}
	return v, nil
}

// lookupCredentialName returns the credential name for the UI's denormalized
// column. Returns "" on miss/nil — the row's credential_id is dangling or
// NULL, both of which the UI renders as "—" or "public".
func (h *AdminHandler) lookupCredentialName(ctx context.Context, id *int64) (string, error) {
	if id == nil || h.creds == nil {
		return "", nil
	}
	c, err := h.creds.Get(ctx, *id)
	if err != nil {
		return "", err
	}
	return c.Name, nil
}

// auditLog is best-effort: a nil logger is silently a no-op so tests and
// edge deployments without audit don't crash. Production wires a real logger.
//
// The actor is pulled from ctx via auth.SubjectFromContext (set by the Connect
// Auth interceptor). When no subject is present (e.g. bootstrap dev mode
// without auth wired), we fall back to "system" — never "admin" (which would
// falsely attribute actions to a real identity).
func (h *AdminHandler) auditLog(ctx context.Context, action, detail string) {
	if h.audit == nil {
		return
	}
	subj := auth.SubjectFromContext(ctx)
	if subj == "" {
		subj = "system" // unauthenticated request — record as system, not a fake admin
	}
	_ = h.audit.Log(ctx, audit.AuditEntry{
		ActorType:  audit.ActorTypeHuman,
		ActorID:    subj,
		Action:     action,
		TargetType: "admin",
		TargetID:   detail,
	})
}

// ============================================================
// Row → proto converters
// ============================================================

type stateBackendRow struct {
	ID           int64
	Name         string
	Kind         string
	Bucket       string
	Region       string
	Endpoint     string
	Encrypt      bool
	LockTable    string
	AccessStyle  string
	CredentialID *int64
	IsDefault    bool
	CreatedAt    time.Time
}

type workspaceRow struct {
	ID           int64
	Name         string
	RemoteURL    string
	DefaultBranch string
	CredentialID *int64
	CreatedAt    time.Time
}

type teamRow struct {
	ID     int64
	Name   string
	Slug   string
	Kind   string
	Status string
}

func credentialToProto(c repo.Credential) *adminv1.Credential {
	last := ""
	if c.LastUsedAt != nil {
		last = c.LastUsedAt.UTC().Format(time.RFC3339Nano)
	}
	return &adminv1.Credential{
		Id:             strconv.FormatInt(c.ID, 10),
		Kind:           c.Kind,
		Name:           c.Name,
		CredentialType: c.CredentialType,
		TargetHost:     c.TargetHost,
		Username:       c.Username,
		HasSecret:      c.HasSecret,
		Status:         c.Status,
		LastUsedAt:     last,
		CreatedAt:      c.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func stateBackendToProto(r stateBackendRow, credName string) *adminv1.StateBackend {
	credID := ""
	if r.CredentialID != nil {
		credID = strconv.FormatInt(*r.CredentialID, 10)
	}
	// Normalize empty AccessStyle to oidc (the seed default).
	accessStyle := r.AccessStyle
	if accessStyle == "" {
		accessStyle = "oidc"
	}
	return &adminv1.StateBackend{
		Id:             strconv.FormatInt(r.ID, 10),
		Name:           r.Name,
		Kind:           r.Kind,
		Bucket:         r.Bucket,
		Region:         r.Region,
		Endpoint:       r.Endpoint,
		AccessStyle:    accessStyle,
		CredentialId:   credID,
		CredentialName: credName,
		IsDefault:      r.IsDefault,
		Encrypt:        r.Encrypt,
		LockTable:      r.LockTable,
		CreatedAt:      r.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func moduleSourceToProto(ms repo.ModuleSource, credName string) *adminv1.ModuleSource {
	credID := ""
	if ms.CredentialID != nil {
		credID = strconv.FormatInt(*ms.CredentialID, 10)
	}
	return &adminv1.ModuleSource{
		Id:             strconv.FormatInt(ms.ID, 10),
		Name:           ms.Name,
		GitUrl:         ms.GitURL,
		DefaultBranch:  ms.DefaultBranch,
		CredentialId:   credID,
		CredentialName: credName,
		IsDefault:      ms.IsDefault,
		CreatedAt:      ms.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func workspaceToProto(r workspaceRow, credName string) *adminv1.Workspace {
	credID := ""
	if r.CredentialID != nil {
		credID = strconv.FormatInt(*r.CredentialID, 10)
	}
	return &adminv1.Workspace{
		Id:             strconv.FormatInt(r.ID, 10),
		Name:           r.Name,
		RemoteUrl:      r.RemoteURL,
		DefaultBranch:  r.DefaultBranch,
		CredentialId:   credID,
		CredentialName: credName,
		CreatedAt:      r.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func teamToProto(t teamRow) *adminv1.Team {
	return &adminv1.Team{
		Id:     strconv.FormatInt(t.ID, 10),
		Name:   t.Name,
		Slug:   t.Slug,
		Kind:   t.Kind,
		Status: t.Status,
	}
}

// hostOfURL extracts the host portion of a git URL for credential matching.
// "git@host:x/y" → "host"; "https://host/x/y" → "host". Returns "" on parse
// failure (caller falls back to empty match = no auto-attach).
func hostOfURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	// SSH form: git@host:path
	if strings.HasPrefix(rawURL, "git@") || strings.HasPrefix(rawURL, "ssh://") {
		s := strings.TrimPrefix(rawURL, "ssh://")
		s = strings.TrimPrefix(s, "git@")
		if i := strings.IndexAny(s, ":/"); i >= 0 {
			return s[:i]
		}
		return s
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}
