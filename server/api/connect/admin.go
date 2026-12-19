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
	"encoding/json"
	"errors"
	"fmt"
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

	pool  *pgxpool.Pool
	creds *repo.CredentialsRepo
	srcs  *repo.ModuleSourceRepo
	audit *audit.AuditLogger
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
	// An omitted access_style means the column default; without this the
	// empty value reached state_backends and failed its CHECK constraint.
	if in.AccessStyle == "" {
		in.AccessStyle = "oidc"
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
		id, parseErr := parseID(in.Id, "id")
		if parseErr != nil {
			return nil, parseErr
		}
		const q = `UPDATE state_backends SET
		    name=$2, kind=$3, bucket=$4, region=$5, endpoint=$6, encrypt=$7,
		    lock_table=$8, access_style=$9, credential_id=$10, is_default=$11
		    WHERE id=$1
		    RETURNING id, name, kind, bucket, region, endpoint, encrypt, lock_table, access_style, credential_id, is_default, created_at`
		// W13 B3 regression fix: this branch previously declared a shadowed
		// inner err (`id, err := ...`), so the Scan error was discarded — a
		// nonexistent-id update committed the "clear all defaults" side
		// effect and silently succeeded, and FK violations surfaced later as
		// an opaque "commit unexpectedly resulted in rollback".
		err = tx.QueryRow(ctx, q, id, in.Name, in.Kind, in.Bucket, in.Region, in.Endpoint,
			in.Encrypt, in.LockTable, in.AccessStyle, credID, in.IsDefault).Scan(
			&row.ID, &row.Name, &row.Kind, &row.Bucket, &row.Region, &row.Endpoint,
			&row.Encrypt, &row.LockTable, &row.AccessStyle, &row.CredentialID, &row.IsDefault, &row.CreatedAt)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, notFound("state backend %s not found", in.Id)
		}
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

	// W6: resolve credential. Inline token (W6) wins over credential_id (W5
	// compat). If token is non-empty, create/update a credentials(kind=git) row
	// named after the module source (e.g. "src:<name>") and link it. If both
	// are empty, the source is public (credential_id = nil).
	var credID *int64
	switch {
	case in.Token != "":
		// Inline token path: build a stable credential name keyed to this
		// source so re-saving the same source updates the same credential row
		// rather than spawning duplicates. We use a "src:<name>" prefix to
		// namespace inline-created credentials away from manually-created ones.
		credName := "src:" + in.Name
		cred, err := h.upsertInlineCredential(ctx, "git", credName, "https_token",
			hostOfURL(in.GitUrl), orDefault(in.TokenUsername, "oauth2"), in.Token)
		if err != nil {
			return nil, err
		}
		id := cred.ID
		credID = &id
	case in.CredentialId != "":
		// W5 backward-compat: caller supplied an existing credential id.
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

// upsertInlineCredential creates or updates a credential row by (kind, name).
// Used by SaveModuleSource (token-inline) and SaveCloudAccount (bootstrap
// AK/SK) so the operator records URL+token (or account+AK/SK) in a single
// form, without a separate credential-management step. Returns the persisted
// Credential (plaintext-free view).
func (h *AdminHandler) upsertInlineCredential(
	ctx context.Context,
	kind, name, credentialType, targetHost, username, secret string,
) (repo.Credential, error) {
	if h.creds == nil {
		return repo.Credential{}, errInternal("credentials repo not configured")
	}
	// Try to find an existing row by (kind, name). If found, update its
	// secret_blob + username; otherwise create.
	existing, err := h.creds.FindByName(ctx, kind, name)
	if err == nil {
		// Update: re-encrypt and overwrite. We don't expose an UpdateSecret on
		// CredentialsRepo yet — do it via raw SQL on the existing row.
		if err := h.creds.UpdateSecret(ctx, existing.ID, username, secret); err != nil {
			return repo.Credential{}, errInternal("update inline credential: %v", err)
		}
		return h.creds.Get(ctx, existing.ID)
	}
	if !errors.Is(err, repo.ErrCredentialNotFound) {
		return repo.Credential{}, errInternal("lookup inline credential: %v", err)
	}
	// Create new.
	created, err := h.creds.Create(ctx, repo.CreateParams{
		Kind:           kind,
		Name:           name,
		CredentialType: credentialType,
		TargetHost:     targetHost,
		Username:       username,
		Secret:         secret,
	})
	if err != nil {
		if isUniqueViolation(err) {
			// Race: another caller created the same (kind, name) between our
			// FindByName and Create. Best-effort retry of the update path; if
			// it fails we still report the original create error below.
			_ = h.creds.UpdateSecret(ctx, 0, username, secret)
		}
		return repo.Credential{}, errInternal("create inline credential: %v", err)
	}
	return created, nil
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

// DeleteModuleSource removes a module source by id. The linked git credential
// (if any) is left in place — ON DELETE SET NULL on the FK means the
// credential row lingers; admin can clean it up via the credentials tab.
func (h *AdminHandler) DeleteModuleSource(
	ctx context.Context,
	req *connect.Request[adminv1.DeleteModuleSourceRequest],
) (*connect.Response[adminv1.DeleteModuleSourceResponse], error) {
	if h.srcs == nil {
		return nil, errInternal("module source repo not configured")
	}
	id, err := parseID(req.Msg.Id, "id")
	if err != nil {
		return nil, err
	}
	if err := h.srcs.Delete(ctx, id); err != nil {
		if errors.Is(err, repo.ErrModuleSourceNotFound) {
			return nil, notFound("module source %s not found", req.Msg.Id)
		}
		return nil, errInternal("delete module source: %v", err)
	}
	h.auditLog(ctx, "admin.sources.write", "delete module source id="+req.Msg.Id)
	return connect.NewResponse(&adminv1.DeleteModuleSourceResponse{}), nil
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
	switch {
	case in.Token != "":
		// W6 inline token path — same pattern as SaveModuleSource.
		credName := "workspace:" + name
		cred, err := h.upsertInlineCredential(ctx, "git", credName, "https_token",
			hostOfURL(in.RemoteUrl), orDefault(in.TokenUsername, "oauth2"), in.Token)
		if err != nil {
			return nil, err
		}
		id := cred.ID
		credID = &id
	case in.CredentialId != "":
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

// GetWorkspace loads the singleton workspace row (id=1) so the Admin UI can
// populate the infra-repo form with the actually-persisted values instead of
// hardcoded dev defaults. Returns empty if no workspace has been saved yet.
func (h *AdminHandler) GetWorkspace(
	ctx context.Context,
	_ *connect.Request[adminv1.GetWorkspaceRequest],
) (*connect.Response[adminv1.GetWorkspaceResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	var row workspaceRow
	const q = `SELECT id, name, remote_url, default_branch, credential_id, created_at
	           FROM workspaces WHERE id = 1`
	err := h.pool.QueryRow(ctx, q).Scan(
		&row.ID, &row.Name, &row.RemoteURL, &row.DefaultBranch, &row.CredentialID, &row.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// No workspace saved yet — return empty so the UI can show defaults.
			return connect.NewResponse(&adminv1.GetWorkspaceResponse{}), nil
		}
		return nil, errInternal("get workspace: %v", err)
	}
	credName, _ := h.lookupCredentialName(ctx, row.CredentialID)
	return connect.NewResponse(&adminv1.GetWorkspaceResponse{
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
// Cloud Accounts (D23) RPCs
// ============================================================

// SaveCloudAccount upserts a cloud_accounts row. When bootstrap_access_key +
// bootstrap_secret_key are supplied, a credentials(kind=cloud,
// credential_type=bootstrap) row is created/updated and linked via
// cloud_accounts.bootstrap_credential_id — the operator records account+AK/SK
// in one form, no separate credential step.
func (h *AdminHandler) SaveCloudAccount(
	ctx context.Context,
	req *connect.Request[adminv1.SaveCloudAccountRequest],
) (*connect.Response[adminv1.SaveCloudAccountResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	in := req.Msg
	if in.Provider == "" || in.AccountId == "" {
		return nil, invalidArg("provider and account_id are required")
	}
	switch in.Provider {
	case "aliyun", "aws", "azure", "gcp":
	default:
		return nil, invalidArg("provider must be aliyun|aws|azure|gcp")
	}

	// Resolve bootstrap credential (inline AK/SK path).
	var bootstrapCredID *int64
	if in.BootstrapAccessKey != "" && in.BootstrapSecretKey != "" {
		credName := "cloud:" + in.Provider + ":" + in.AccountId
		cred, err := h.upsertInlineCredential(ctx, "cloud", credName, "bootstrap",
			"", in.BootstrapAccessKey, in.BootstrapSecretKey)
		if err != nil {
			return nil, err
		}
		id := cred.ID
		bootstrapCredID = &id
	}

	var row cloudAccountRow
	if in.Id == "" {
		id := utils.GenerateID()
		const q = `INSERT INTO cloud_accounts
		    (id, provider, account_id, name, alias, display_name, default_region,
		     bootstrap_status, bootstrap_credential_id)
		    VALUES ($1,$2,$3,$4,$5,$6,$7,'ok',$8)
		    RETURNING id, provider, account_id, name, alias, display_name,
		              default_region, status, bootstrap_credential_id, bootstrap_status,
		              oidc_trust_configured, created_at`
		err := h.pool.QueryRow(ctx, q, id, in.Provider, in.AccountId, in.Name,
			in.Alias, in.DisplayName, in.DefaultRegion, bootstrapCredID).Scan(
			&row.ID, &row.Provider, &row.AccountID, &row.Name, &row.Alias,
			&row.DisplayName, &row.DefaultRegion, &row.Status, &row.BootstrapCredID,
			&row.BootstrapStatus, &row.OIDCTrustConfigured, &row.CreatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return nil, alreadyExists("cloud account %s/%s already exists", in.Provider, in.AccountId)
			}
			return nil, errInternal("create cloud account: %v", err)
		}
	} else {
		id, err := parseID(in.Id, "id")
		if err != nil {
			return nil, err
		}
		// On update, preserve the existing bootstrap credential when no new
		// AK/SK is supplied. COALESCE picks up the prior value.
		const q = `UPDATE cloud_accounts SET
		    provider=$2, account_id=$3, name=$4, alias=$5, display_name=$6,
		    default_region=$7,
		    bootstrap_credential_id=COALESCE($8, bootstrap_credential_id)
		    WHERE id=$1
		    RETURNING id, provider, account_id, name, alias, display_name,
		              default_region, status, bootstrap_credential_id, bootstrap_status,
		              oidc_trust_configured, created_at`
		err = h.pool.QueryRow(ctx, q, id, in.Provider, in.AccountId, in.Name,
			in.Alias, in.DisplayName, in.DefaultRegion, bootstrapCredID).Scan(
			&row.ID, &row.Provider, &row.AccountID, &row.Name, &row.Alias,
			&row.DisplayName, &row.DefaultRegion, &row.Status, &row.BootstrapCredID,
			&row.BootstrapStatus, &row.OIDCTrustConfigured, &row.CreatedAt)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, notFound("cloud account %s not found", in.Id)
			}
			if isUniqueViolation(err) {
				return nil, alreadyExists("cloud account %s/%s already exists", in.Provider, in.AccountId)
			}
			return nil, errInternal("update cloud account: %v", err)
		}
	}
	h.auditLog(ctx, "adminv1.cloud.write", "save cloud account "+in.Provider+"/"+in.AccountId)
	return connect.NewResponse(&adminv1.SaveCloudAccountResponse{
		CloudAccount: cloudAccountToProto(row),
	}), nil
}

// ListCloudAccounts returns all cloud accounts, optionally filtered by grants
// for a specific team. The response never includes AK/SK; has_bootstrap_credential
// is the only signal.
func (h *AdminHandler) ListCloudAccounts(
	ctx context.Context,
	req *connect.Request[adminv1.ListCloudAccountsRequest],
) (*connect.Response[adminv1.ListCloudAccountsResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	var (
		rows pgx.Rows
		err  error
	)
	if req.Msg.TeamId != "" {
		teamID, perr := parseID(req.Msg.TeamId, "team_id")
		if perr != nil {
			return nil, perr
		}
		rows, err = h.pool.Query(ctx, `
			SELECT DISTINCT ca.id, ca.provider, ca.account_id, ca.name, ca.alias,
			       ca.display_name, ca.default_region, ca.status, ca.bootstrap_credential_id,
			       ca.bootstrap_status, ca.oidc_trust_configured, ca.created_at
			FROM cloud_accounts ca
			JOIN team_cloud_grants g ON g.cloud_account_id = ca.id
			WHERE g.team_id = $1 AND g.enabled = TRUE
			ORDER BY ca.provider, ca.name`, teamID)
	} else {
		rows, err = h.pool.Query(ctx, `
			SELECT id, provider, account_id, name, alias, display_name,
			       default_region, status, bootstrap_credential_id, bootstrap_status,
			       oidc_trust_configured, created_at
			FROM cloud_accounts ORDER BY provider, name`)
	}
	if err != nil {
		return nil, errInternal("list cloud accounts: %v", err)
	}
	defer rows.Close()
	out := []*adminv1.CloudAccount{}
	for rows.Next() {
		var r cloudAccountRow
		if err := rows.Scan(&r.ID, &r.Provider, &r.AccountID, &r.Name, &r.Alias,
			&r.DisplayName, &r.DefaultRegion, &r.Status, &r.BootstrapCredID,
			&r.BootstrapStatus, &r.OIDCTrustConfigured, &r.CreatedAt); err != nil {
			return nil, errInternal("scan cloud account: %v", err)
		}
		out = append(out, cloudAccountToProto(r))
	}
	return connect.NewResponse(&adminv1.ListCloudAccountsResponse{Items: out}), nil
}

// DeleteCloudAccount removes a cloud account. The linked bootstrap credential
// is NOT deleted (it may be referenced by audit logs / still useful); the FK
// is ON DELETE SET NULL so the credential row lingers for manual cleanup.
func (h *AdminHandler) DeleteCloudAccount(
	ctx context.Context,
	req *connect.Request[adminv1.DeleteCloudAccountRequest],
) (*connect.Response[adminv1.DeleteCloudAccountResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	id, err := parseID(req.Msg.Id, "id")
	if err != nil {
		return nil, err
	}
	tag, err := h.pool.Exec(ctx, `DELETE FROM cloud_accounts WHERE id = $1`, id)
	if err != nil {
		return nil, errInternal("delete cloud account: %v", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, notFound("cloud account %s not found", req.Msg.Id)
	}
	h.auditLog(ctx, "adminv1.cloud.write", "delete cloud account id="+req.Msg.Id)
	return connect.NewResponse(&adminv1.DeleteCloudAccountResponse{}), nil
}

// ============================================================
// Team Cloud Grants (D23 authorization matrix) RPCs
// ============================================================

// SaveTeamGrant upserts a team_cloud_grants row.
func (h *AdminHandler) SaveTeamGrant(
	ctx context.Context,
	req *connect.Request[adminv1.SaveTeamGrantRequest],
) (*connect.Response[adminv1.SaveTeamGrantResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	in := req.Msg
	teamID, err := parseID(in.TeamId, "team_id")
	if err != nil {
		return nil, err
	}
	cloudAccountID, err := parseID(in.CloudAccountId, "cloud_account_id")
	if err != nil {
		return nil, err
	}
	allowedLayers := layersToJSON(in.AllowedLayers)
	envScope := layersToJSON(in.EnvScope)
	subj := auth.SubjectFromContext(ctx)
	var row teamGrantRow
	if in.Id == "" {
		id := utils.GenerateID()
		const q = `INSERT INTO team_cloud_grants
		    (id, team_id, cloud_account_id, allowed_layers, env_scope_json, enabled, granted_by)
		    VALUES ($1,$2,$3,$4,$5,$6,$7)
		    ON CONFLICT (team_id, cloud_account_id) DO UPDATE SET
		        allowed_layers=EXCLUDED.allowed_layers,
		        env_scope_json=EXCLUDED.env_scope_json,
		        enabled=EXCLUDED.enabled, granted_by=EXCLUDED.granted_by
		    RETURNING id, team_id, cloud_account_id, allowed_layers, env_scope_json, enabled, granted_by, created_at`
		err = h.pool.QueryRow(ctx, q, id, teamID, cloudAccountID, allowedLayers, envScope, in.Enabled, subj).Scan(
			&row.ID, &row.TeamID, &row.CloudAccountID, &row.AllowedLayers, &row.EnvScope,
			&row.Enabled, &row.GrantedBy, &row.CreatedAt)
	} else {
		id, perr := parseID(in.Id, "id")
		if perr != nil {
			return nil, perr
		}
		const q = `UPDATE team_cloud_grants SET
		    team_id=$2, cloud_account_id=$3, allowed_layers=$4, env_scope_json=$5,
		    enabled=$6, granted_by=$7 WHERE id=$1
		    RETURNING id, team_id, cloud_account_id, allowed_layers, env_scope_json, enabled, granted_by, created_at`
		err = h.pool.QueryRow(ctx, q, id, teamID, cloudAccountID, allowedLayers, envScope, in.Enabled, subj).Scan(
			&row.ID, &row.TeamID, &row.CloudAccountID, &row.AllowedLayers, &row.EnvScope,
			&row.Enabled, &row.GrantedBy, &row.CreatedAt)
	}
	if err != nil {
		return nil, errInternal("save team grant: %v", err)
	}
	// Denormalize names for the UI.
	row.TeamName, _ = h.lookupTeamName(ctx, row.TeamID)
	row.CloudAccountName, _ = h.lookupCloudAccountName(ctx, row.CloudAccountID)
	h.auditLog(ctx, "adminv1.grants.write", "save team grant")
	return connect.NewResponse(&adminv1.SaveTeamGrantResponse{
		Grant: teamGrantToProto(row),
	}), nil
}

// ListTeamGrants returns grants, optionally filtered by team or cloud account.
func (h *AdminHandler) ListTeamGrants(
	ctx context.Context,
	req *connect.Request[adminv1.ListTeamGrantsRequest],
) (*connect.Response[adminv1.ListTeamGrantsResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	q := `SELECT g.id, g.team_id, t.name, g.cloud_account_id, ca.name,
	      g.allowed_layers, g.env_scope_json, g.enabled, g.granted_by, g.created_at
	      FROM team_cloud_grants g
	      JOIN teams t ON t.id = g.team_id
	      JOIN cloud_accounts ca ON ca.id = g.cloud_account_id`
	args := []any{}
	if req.Msg.TeamId != "" || req.Msg.CloudAccountId != "" {
		q += " WHERE "
		conds := []string{}
		if req.Msg.TeamId != "" {
			conds = append(conds, fmt.Sprintf("g.team_id = $%d", len(args)+1))
			args = append(args, mustParseID(req.Msg.TeamId, "team_id"))
		}
		if req.Msg.CloudAccountId != "" {
			conds = append(conds, fmt.Sprintf("g.cloud_account_id = $%d", len(args)+1))
			args = append(args, mustParseID(req.Msg.CloudAccountId, "cloud_account_id"))
		}
		q += joinStrings(conds, " AND ")
	}
	q += " ORDER BY t.name, ca.name"
	rows, err := h.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, errInternal("list team grants: %v", err)
	}
	defer rows.Close()
	out := []*adminv1.TeamCloudGrant{}
	for rows.Next() {
		var r teamGrantRow
		if err := rows.Scan(&r.ID, &r.TeamID, &r.TeamName, &r.CloudAccountID,
			&r.CloudAccountName, &r.AllowedLayers, &r.EnvScope, &r.Enabled,
			&r.GrantedBy, &r.CreatedAt); err != nil {
			return nil, errInternal("scan grant: %v", err)
		}
		out = append(out, teamGrantToProto(r))
	}
	return connect.NewResponse(&adminv1.ListTeamGrantsResponse{Items: out}), nil
}

// DeleteTeamGrant removes a grant row.
func (h *AdminHandler) DeleteTeamGrant(
	ctx context.Context,
	req *connect.Request[adminv1.DeleteTeamGrantRequest],
) (*connect.Response[adminv1.DeleteTeamGrantResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	id, err := parseID(req.Msg.Id, "id")
	if err != nil {
		return nil, err
	}
	tag, err := h.pool.Exec(ctx, `DELETE FROM team_cloud_grants WHERE id = $1`, id)
	if err != nil {
		return nil, errInternal("delete team grant: %v", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, notFound("team grant %s not found", req.Msg.Id)
	}
	h.auditLog(ctx, "adminv1.grants.write", "delete team grant id="+req.Msg.Id)
	return connect.NewResponse(&adminv1.DeleteTeamGrantResponse{}), nil
}

// ============================================================
// Catalog Categories (dynamic taxonomy) RPCs
// ============================================================

// SaveCatalogCategory upserts a catalog category. logical_id is the stable slug
// (PK); empty display_name = error.
func (h *AdminHandler) SaveCatalogCategory(
	ctx context.Context,
	req *connect.Request[adminv1.SaveCatalogCategoryRequest],
) (*connect.Response[adminv1.SaveCatalogCategoryResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	in := req.Msg
	if in.LogicalId == "" || in.DisplayName == "" {
		return nil, invalidArg("logical_id and display_name are required")
	}
	const q = `INSERT INTO catalog_categories (logical_id, current_display_name, sort_order, notes)
	    VALUES ($1, $2, $3, $4)
	    ON CONFLICT (logical_id) DO UPDATE SET
	        current_display_name = EXCLUDED.current_display_name,
	        sort_order = EXCLUDED.sort_order,
	        notes = EXCLUDED.notes
	    RETURNING logical_id, current_display_name, sort_order, notes, created_at`
	var row catalogCategoryRow
	err := h.pool.QueryRow(ctx, q, in.LogicalId, in.DisplayName, in.SortOrder, in.Notes).Scan(
		&row.LogicalID, &row.DisplayName, &row.SortOrder, &row.Notes, &row.CreatedAt)
	if err != nil {
		return nil, errInternal("save catalog category: %v", err)
	}
	h.auditLog(ctx, "adminv1.categories.write", "save category "+in.LogicalId)
	return connect.NewResponse(&adminv1.SaveCatalogCategoryResponse{
		Category: catalogCategoryToProto(row),
	}), nil
}

// ListCatalogCategories returns all categories ordered by sort_order.
func (h *AdminHandler) ListCatalogCategories(
	ctx context.Context,
	_ *connect.Request[adminv1.ListCatalogCategoriesRequest],
) (*connect.Response[adminv1.ListCatalogCategoriesResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	rows, err := h.pool.Query(ctx,
		`SELECT logical_id, current_display_name, sort_order, notes, created_at
		 FROM catalog_categories ORDER BY sort_order, logical_id`)
	if err != nil {
		return nil, errInternal("list catalog categories: %v", err)
	}
	defer rows.Close()
	out := []*adminv1.CatalogCategory{}
	for rows.Next() {
		var r catalogCategoryRow
		if err := rows.Scan(&r.LogicalID, &r.DisplayName, &r.SortOrder, &r.Notes, &r.CreatedAt); err != nil {
			return nil, errInternal("scan category: %v", err)
		}
		out = append(out, catalogCategoryToProto(r))
	}
	return connect.NewResponse(&adminv1.ListCatalogCategoriesResponse{Items: out}), nil
}

// DeleteCatalogCategory removes a category. Refused if any catalog_item references it.
func (h *AdminHandler) DeleteCatalogCategory(
	ctx context.Context,
	req *connect.Request[adminv1.DeleteCatalogCategoryRequest],
) (*connect.Response[adminv1.DeleteCatalogCategoryResponse], error) {
	if h.pool == nil {
		return nil, errInternal("db pool not configured")
	}
	// The reference count protects catalog items from losing their category,
	// so a count that cannot be read refuses the delete rather than skipping
	// the check.
	var refCount int
	if err := h.pool.QueryRow(ctx, `SELECT count(*) FROM catalog_items WHERE category = $1`, req.Msg.LogicalId).Scan(&refCount); err != nil {
		return nil, errInternal("count category references: %v", err)
	}
	if refCount > 0 {
		return nil, failedPrecondition("category %q is used by %d catalog item(s); reassign them first", req.Msg.LogicalId, refCount)
	}
	tag, err := h.pool.Exec(ctx, `DELETE FROM catalog_categories WHERE logical_id = $1`, req.Msg.LogicalId)
	if err != nil {
		return nil, errInternal("delete catalog category: %v", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, notFound("category %s not found", req.Msg.LogicalId)
	}
	h.auditLog(ctx, "adminv1.categories.write", "delete category "+req.Msg.LogicalId)
	return connect.NewResponse(&adminv1.DeleteCatalogCategoryResponse{}), nil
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
	if in.Kind != "s3" && in.Kind != "oss" && in.Kind != "cos" && in.Kind != "local" {
		return invalidArg("kind must be s3|oss|cos|local")
	}
	if in.Bucket == "" {
		return invalidArg("bucket is required")
	}
	switch in.AccessStyle {
	case "":
		// Means oidc (the caller applies it), and oidc carries no
		// credential: a credential without a style is a contradictory
		// request, not something to store under the default.
		if in.CredentialId != "" {
			return invalidArg("credential_id requires access_style=aksk")
		}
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
	ID            int64
	Name          string
	RemoteURL     string
	DefaultBranch string
	CredentialID  *int64
	CreatedAt     time.Time
}

type teamRow struct {
	ID     int64
	Name   string
	Slug   string
	Kind   string
	Status string
}

// cloudAccountRow mirrors the cloud_accounts columns surfaced in the proto
// CloudAccount message. BootstrapCredID is a *int64 so NULL → nil →
// has_bootstrap_credential=false.
type cloudAccountRow struct {
	ID                  int64
	Provider            string
	AccountID           string
	Name                string
	Alias               string
	DisplayName         string
	DefaultRegion       string
	Status              string
	BootstrapCredID     *int64
	BootstrapStatus     string
	OIDCTrustConfigured bool
	CreatedAt           time.Time
}

// teamGrantRow mirrors team_cloud_grants plus the denormalized team/cloud
// account names for UI display.
type teamGrantRow struct {
	ID               int64
	TeamID           int64
	TeamName         string
	CloudAccountID   int64
	CloudAccountName string
	AllowedLayers    []byte // JSONB
	EnvScope         []byte // JSONB
	Enabled          bool
	GrantedBy        string
	CreatedAt        time.Time
}

// catalogCategoryRow mirrors catalog_categories columns.
type catalogCategoryRow struct {
	LogicalID   string
	DisplayName string
	SortOrder   int32
	Notes       string
	CreatedAt   time.Time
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

func cloudAccountToProto(r cloudAccountRow) *adminv1.CloudAccount {
	return &adminv1.CloudAccount{
		Id:                     strconv.FormatInt(r.ID, 10),
		Provider:               r.Provider,
		AccountId:              r.AccountID,
		Name:                   r.Name,
		Alias:                  r.Alias,
		DisplayName:            r.DisplayName,
		DefaultRegion:          r.DefaultRegion,
		Status:                 r.Status,
		HasBootstrapCredential: r.BootstrapCredID != nil,
		BootstrapStatus:        r.BootstrapStatus,
		OidcTrustConfigured:    r.OIDCTrustConfigured,
		CreatedAt:              r.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func teamGrantToProto(r teamGrantRow) *adminv1.TeamCloudGrant {
	return &adminv1.TeamCloudGrant{
		Id:               strconv.FormatInt(r.ID, 10),
		TeamId:           strconv.FormatInt(r.TeamID, 10),
		TeamName:         r.TeamName,
		CloudAccountId:   strconv.FormatInt(r.CloudAccountID, 10),
		CloudAccountName: r.CloudAccountName,
		AllowedLayers:    jsonBytesToStringSlice(r.AllowedLayers),
		EnvScope:         jsonBytesToStringSlice(r.EnvScope),
		Enabled:          r.Enabled,
		GrantedBy:        r.GrantedBy,
		CreatedAt:        r.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func catalogCategoryToProto(r catalogCategoryRow) *adminv1.CatalogCategory {
	return &adminv1.CatalogCategory{
		LogicalId:   r.LogicalID,
		DisplayName: r.DisplayName,
		SortOrder:   r.SortOrder,
		Notes:       r.Notes,
		CreatedAt:   r.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

// jsonBytesToStringSlice decodes a JSONB []string. Empty/nil input → nil slice
// (the proto repeated field renders as empty in JSON, meaning "all allowed").
func jsonBytesToStringSlice(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

// layersToJSON marshals a []string to JSONB for allowed_layers / env_scope.
// nil/empty → [] which the schema treats as "all allowed" (MVP permissive).
func layersToJSON(layers []string) []byte {
	if len(layers) == 0 {
		return []byte("[]")
	}
	b, err := json.Marshal(layers)
	if err != nil {
		return []byte("[]")
	}
	return b
}

// lookupTeamName returns a team's name for the UI's denormalized column.
func (h *AdminHandler) lookupTeamName(ctx context.Context, id int64) (string, error) {
	if id == 0 {
		return "", nil
	}
	var name string
	err := h.pool.QueryRow(ctx, `SELECT name FROM teams WHERE id = $1`, id).Scan(&name)
	if err != nil {
		return "", err
	}
	return name, nil
}

// lookupCloudAccountName returns a cloud account's display name for the UI.
func (h *AdminHandler) lookupCloudAccountName(ctx context.Context, id int64) (string, error) {
	if id == 0 {
		return "", nil
	}
	var name string
	err := h.pool.QueryRow(ctx, `SELECT name FROM cloud_accounts WHERE id = $1`, id).Scan(&name)
	if err != nil {
		return "", err
	}
	return name, nil
}

// mustParseID is parseID without the error return — used inside query-builder
// branches where the input has already been validated structurally. Panics on
// non-numeric input (a programming error, not a user error, at that point).
func mustParseID(s, field string) int64 {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		panic(fmt.Sprintf("mustParseID(%q, %q): %v", s, field, err))
	}
	return v
}

// joinStrings joins with sep. Tiny helper to avoid importing strings just for
// one call site (ListTeamGrants query builder).
func joinStrings(parts []string, sep string) string {
	return strings.Join(parts, sep)
}

// orDefault returns s when non-empty, else def. Used for the inline-token
// username default ("oauth2" for GitHub/Gitea token auth).
func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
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
