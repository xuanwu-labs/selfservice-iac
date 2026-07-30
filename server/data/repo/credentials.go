// Package repo — credentials.go: hand-written SQL over the credentials table.
//
// Why hand-written (not sqlc): secret_blob holds AES-256-GCM ciphertext that
// must be encrypted before INSERT and decrypted only inside Resolve() — never
// surfaced by List/Get. Encoding this rule as a sqlc query type would let a
// caller accidentally read secret_blob; the typed surface here keeps the
// plaintext behind a single Resolve() entrypoint.
//
// The returned Credential struct intentionally has NO SecretBlob field, so
// callers cannot leak it through JSON/proto serialization even by accident.
package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
)

// CredentialKind enumerates the credentials.kind values allowed by the DB
// CHECK constraint. MVP surfaces only git+state; cloud+registry are reserved
// for Phase 2 (schema accepts them today, no UI yet).
const (
	CredentialKindGit       = "git"
	CredentialKindState     = "state"
	CredentialKindCloud     = "cloud"     // Phase 2
	CredentialKindRegistry  = "registry"  // Phase 2
)

// Credential is the safe (plaintext-free) view of a credentials row. The
// secret_blob column is intentionally absent — it can only be obtained via
// CredentialsRepo.Resolve, which returns the decrypted (username, secret) to
// an injection caller and is never serialized to an API response.
type Credential struct {
	ID             int64
	Kind           string
	Name           string
	CredentialType string
	TargetHost     string
	Username       string
	HasSecret      bool // true iff secret_blob != ''
	SecretRef      string
	Status         string
	LastUsedAt     *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// CredentialsRepo is the data layer for the credentials table. It owns the
// SecretStore reference so encryption is centralized — services never see the
// raw AES key.
type CredentialsRepo struct {
	pool  *pgxpool.Pool
	store *secrets.SecretStore
}

// NewCredentialsRepo constructs a CredentialsRepo. store MUST be non-nil — a
// nil store is a startup misconfiguration that we surface immediately (the
// alternative is a per-request panic on the first Create/Resolve call, which
// is worse). Tests that don't exercise Create/Resolve may pass nil directly
// to &CredentialsRepo{...}.
func NewCredentialsRepo(pool *pgxpool.Pool, store *secrets.SecretStore) *CredentialsRepo {
	if store == nil {
		panic("credentials: NewCredentialsRepo called with nil SecretStore — wire misconfiguration")
	}
	return &CredentialsRepo{pool: pool, store: store}
}

// CreateParams is the input to Create. Secret is the plaintext; it is
// encrypted before INSERT and never persisted as-is.
type CreateParams struct {
	Kind           string
	Name           string
	CredentialType string
	TargetHost     string
	Username       string
	Secret         string // plaintext; encrypted before storage
}

// Create inserts a new credentials row. Returns the safe view (no plaintext).
// Errors on UNIQUE(kind, name) conflict with pgconn.PgError code 23505; the
// caller should map that to AlreadyExists.
func (r *CredentialsRepo) Create(ctx context.Context, p CreateParams) (Credential, error) {
	if r.store == nil {
		return Credential{}, ErrStoreMissing
	}
	aad := secrets.MakeAAD(p.Kind, p.Name)
	blob, err := r.store.Encrypt(p.Secret, aad)
	if err != nil {
		return Credential{}, fmt.Errorf("credentials: encrypt: %w", err)
	}
	id := utils.GenerateID()
	const q = `INSERT INTO credentials
	    (id, kind, name, credential_type, target_host, username, secret_blob, status)
	    VALUES ($1, $2, $3, $4, $5, $6, $7, 'active')
	    RETURNING id, kind, name, credential_type, target_host, username,
	              (secret_blob <> '') AS has_secret, secret_ref, status,
	              last_used_at, created_at, updated_at`
	return r.scanOne(ctx, q, id, p.Kind, p.Name, p.CredentialType, p.TargetHost, p.Username, blob)
}

// List returns all credentials, optionally filtered by kind. Order: created_at
// DESC (most recently added first — matches Admin UI expectations).
func (r *CredentialsRepo) List(ctx context.Context, kind string) ([]Credential, error) {
	if kind == "" {
		const q = `SELECT id, kind, name, credential_type, target_host, username,
		           (secret_blob <> '') AS has_secret, secret_ref, status,
		           last_used_at, created_at, updated_at
		           FROM credentials ORDER BY created_at DESC`
		rows, err := r.pool.Query(ctx, q)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, rowToCredential)
	}
	const q = `SELECT id, kind, name, credential_type, target_host, username,
	           (secret_blob <> '') AS has_secret, secret_ref, status,
	           last_used_at, created_at, updated_at
	           FROM credentials WHERE kind = $1 ORDER BY created_at DESC`
	rows, err := r.pool.Query(ctx, q, kind)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, rowToCredential)
}

// Get returns the safe view of a single credential by id.
func (r *CredentialsRepo) Get(ctx context.Context, id int64) (Credential, error) {
	const q = `SELECT id, kind, name, credential_type, target_host, username,
	           (secret_blob <> '') AS has_secret, secret_ref, status,
	           last_used_at, created_at, updated_at
	           FROM credentials WHERE id = $1`
	return r.scanOne(ctx, q, id)
}

// FindByHost returns the first active credential of the given kind whose
// target_host matches. Used by module registration to auto-attach a git
// credential by URL host. Returns the sentinel ErrCredentialNotFound when no
// match (which the caller may treat as "fall back to manual selection").
func (r *CredentialsRepo) FindByHost(ctx context.Context, kind, host string) (Credential, error) {
	const q = `SELECT id, kind, name, credential_type, target_host, username,
	           (secret_blob <> '') AS has_secret, secret_ref, status,
	           last_used_at, created_at, updated_at
	           FROM credentials
	           WHERE kind = $1 AND target_host = $2 AND status = 'active'
	           ORDER BY created_at DESC LIMIT 1`
	return r.scanOne(ctx, q, kind, host)
}

// ErrCredentialNotFound is returned by Get/FindByHost/Resolve when no row matches.
var ErrCredentialNotFound = errors.New("credentials: not found")

// ErrCredentialNotActive is returned by Resolve when the row exists but is
// not in 'active' status (e.g. revoked/expired). Distinct from NotFound so
// callers can branch on "exists but unusable" vs "no such row".
var ErrCredentialNotActive = errors.New("credentials: not active")

// ErrStoreMissing is returned when the repo was constructed without a
// SecretStore. The constructor panics on nil store, so this only fires for
// callers that built the struct literal directly (tests). Returning a typed
// error here is safer than panicking on a per-request code path.
var ErrStoreMissing = errors.New("credentials: SecretStore not configured")

// ResolvedSecret is the (username, plaintext-secret) pair returned to an
// injection caller (git clone, state backend init). The caller MUST zero the
// Secret field after use (defer secrets.ZeroBytes([]byte(res.Secret))).
type ResolvedSecret struct {
	Username string
	Secret   string
}

// Resolve decrypts the secret for the given credential id. This is the ONLY
// path that produces plaintext; it is intended for the CredentialResolver
// (git clone / state backend injection) and MUST NOT be called from a handler
// that returns to the API layer.
func (r *CredentialsRepo) Resolve(ctx context.Context, id int64) (ResolvedSecret, error) {
	if r.store == nil {
		return ResolvedSecret{}, ErrStoreMissing
	}
	var (
		username, blob, kind, name, status string
	)
	const q = `SELECT username, secret_blob, kind, name, status
	           FROM credentials WHERE id = $1`
	err := r.pool.QueryRow(ctx, q, id).Scan(&username, &blob, &kind, &name, &status)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ResolvedSecret{}, ErrCredentialNotFound
		}
		return ResolvedSecret{}, err
	}
	if status != "active" {
		return ResolvedSecret{}, fmt.Errorf("%w: id=%d status=%s", ErrCredentialNotActive, id, status)
	}
	plain, err := r.store.Decrypt(blob, secrets.MakeAAD(kind, name))
	if err != nil {
		return ResolvedSecret{}, fmt.Errorf("credentials: decrypt id=%d: %w", id, err)
	}
	return ResolvedSecret{Username: username, Secret: plain}, nil
}

// FindByName returns the credential with the given (kind, name). Used by the
// inline-credential upsert path (SaveModuleSource token-inline, SaveCloudAccount
// bootstrap) to find an existing row to update rather than creating a duplicate.
func (r *CredentialsRepo) FindByName(ctx context.Context, kind, name string) (Credential, error) {
	const q = `SELECT id, kind, name, credential_type, target_host, username,
	           (secret_blob <> '') AS has_secret, secret_ref, status,
	           last_used_at, created_at, updated_at
	           FROM credentials WHERE kind = $1 AND name = $2`
	return r.scanOne(ctx, q, kind, name)
}

// UpdateSecret re-encrypts and overwrites the username + secret_blob for the
// given id. Used by the inline-credential path when the operator re-saves a
// module source / cloud account with a new token / AK. The plaintext is
// encrypted before any DB write. id=0 with the FindByName flow is invalid —
// callers MUST resolve the id first.
func (r *CredentialsRepo) UpdateSecret(ctx context.Context, id int64, username, secret string) error {
	if r.store == nil {
		return ErrStoreMissing
	}
	// We need kind+name for the AAD. Fetch first.
	var kind, name string
	err := r.pool.QueryRow(ctx, `SELECT kind, name FROM credentials WHERE id = $1`, id).
		Scan(&kind, &name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCredentialNotFound
		}
		return err
	}
	blob, err := r.store.Encrypt(secret, secrets.MakeAAD(kind, name))
	if err != nil {
		return fmt.Errorf("credentials: encrypt for update: %w", err)
	}
	tag, err := r.pool.Exec(ctx,
		`UPDATE credentials SET username = $2, secret_blob = $3 WHERE id = $1`,
		id, username, blob)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCredentialNotFound
	}
	return nil
}

// TouchLastUsed updates last_used_at for the given id to now. Called after a
// successful injection so the Admin UI can surface rotation hints.
func (r *CredentialsRepo) TouchLastUsed(ctx context.Context, id int64) error {
	const q = `UPDATE credentials SET last_used_at = now() WHERE id = $1`
	_, err := r.pool.Exec(ctx, q, id)
	return err
}

// Delete removes a credential row. Callers SHOULD check for inbound FK
// references (state_backends/workspaces/modules/module_sources) first and
// surface a friendlier error; ON DELETE SET NULL means a delete will not
// cascade-fail at the DB, so this guard is the application's responsibility.
func (r *CredentialsRepo) Delete(ctx context.Context, id int64) error {
	const q = `DELETE FROM credentials WHERE id = $1`
	tag, err := r.pool.Exec(ctx, q, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCredentialNotFound
	}
	return nil
}

// CountReferences returns the number of inbound FK references across
// state_backends / workspaces / modules / module_sources. Used by Delete to
// guard against removing a credential still in use.
func (r *CredentialsRepo) CountReferences(ctx context.Context, id int64) (int, error) {
	var n int
	const q = `SELECT
	    (SELECT count(*) FROM state_backends WHERE credential_id = $1) +
	    (SELECT count(*) FROM workspaces    WHERE credential_id = $1) +
	    (SELECT count(*) FROM modules       WHERE git_credential_id = $1) +
	    (SELECT count(*) FROM module_sources WHERE credential_id = $1)`
	err := r.pool.QueryRow(ctx, q, id).Scan(&n)
	return n, err
}

// scanOne runs a query returning a single Credential row.
func (r *CredentialsRepo) scanOne(ctx context.Context, q string, args ...any) (Credential, error) {
	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return Credential{}, err
	}
	defer rows.Close()
	c, err := pgx.CollectOneRow(rows, rowToCredential)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, ErrCredentialNotFound
	}
	return c, err
}

// rowToCredential maps a scan row to a Credential. Field order MUST match the
// SELECT column order in every query above. The signature accepts
// pgx.CollectableRow so the same function works with both CollectRows (Rows)
// and CollectOneRow (Row).
func rowToCredential(row pgx.CollectableRow) (Credential, error) {
	var c Credential
	err := row.Scan(
		&c.ID, &c.Kind, &c.Name, &c.CredentialType, &c.TargetHost, &c.Username,
		&c.HasSecret, &c.SecretRef, &c.Status, &c.LastUsedAt, &c.CreatedAt, &c.UpdatedAt,
	)
	return c, err
}
