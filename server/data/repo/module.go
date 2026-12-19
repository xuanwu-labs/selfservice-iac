package repo

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

// ModuleRepo wraps *generated.Queries for module-specific operations.
// modules uses status-based lifecycle (no deleted_at): status tracks state.
type ModuleRepo struct {
	pool    *pgxpool.Pool
	queries *generated.Queries
}

// NewModuleRepo creates a ModuleRepo bound to the given pool.
func NewModuleRepo(pool *pgxpool.Pool) *ModuleRepo {
	return &ModuleRepo{pool: pool, queries: generated.New(pool)}
}

// Pool returns the underlying pgxpool (exposed for tests that need to construct
// sibling Repos against the same test DB; not for production cross-Repo use).
func (r *ModuleRepo) Pool() *pgxpool.Pool {
	return r.pool
}

// GetByID returns the module by ID.
func (r *ModuleRepo) GetByID(ctx context.Context, id int64) (generated.Module, error) {
	return r.queries.GetModule(ctx, id)
}

// GetByGitSource returns the module matching a git source URL.
func (r *ModuleRepo) GetByGitSource(ctx context.Context, gitSource string) (generated.Module, error) {
	return r.queries.GetModuleByGitSource(ctx, gitSource)
}

// List returns all modules ordered by name.
func (r *ModuleRepo) List(ctx context.Context) ([]generated.Module, error) {
	return r.queries.ListModules(ctx)
}

// ListByLayer returns modules in a given layer.
func (r *ModuleRepo) ListByLayer(ctx context.Context, layer string) ([]generated.Module, error) {
	return r.queries.ListModulesByLayer(ctx, layer)
}

// ListByOwner returns modules owned by a team.
func (r *ModuleRepo) ListByOwner(ctx context.Context, ownerTeamID int64) ([]generated.Module, error) {
	return r.queries.ListModulesByOwner(ctx, ownerTeamID)
}

// Create creates a new module.
func (r *ModuleRepo) Create(ctx context.Context, arg generated.CreateModuleParams) (generated.Module, error) {
	return r.queries.CreateModule(ctx, arg)
}

// Update updates a module's mutable fields.
func (r *ModuleRepo) Update(ctx context.Context, arg generated.UpdateModuleParams) (generated.Module, error) {
	return r.queries.UpdateModule(ctx, arg)
}

// UpdateStatus updates a module's lifecycle status.
func (r *ModuleRepo) UpdateStatus(ctx context.Context, arg generated.UpdateModuleStatusParams) (generated.Module, error) {
	return r.queries.UpdateModuleStatus(ctx, arg)
}

// SetGitCredential attaches a git credential (kind=git) to a module row,
// persisting modules.git_credential_id. Pass 0 to clear (public repo).
// This is hand-written SQL because the sqlc-generated CreateModule/Update
// queries predate migration 017's git_credential_id column and have not been
// regenerated. Used by RegistryService.RegisterModule to persist the binding
// it just used to clone (doc 09 §6.1).
func (r *ModuleRepo) SetGitCredential(ctx context.Context, moduleID, credentialID int64) error {
	var c *int64
	if credentialID != 0 {
		c = &credentialID
	}
	_, err := r.pool.Exec(ctx,
		`UPDATE modules SET git_credential_id = $2 WHERE id = $1`, moduleID, c)
	return err
}

// CreateWithVersion creates a module and its first version in a single
// transaction (cross-table atomic write). On success both rows are committed;
// on any error the transaction is rolled back. This is the canonical example
// of the W1-02 D3 transaction pattern (pool.Begin + WithTx + Commit).
func (r *ModuleRepo) CreateWithVersion(
	ctx context.Context,
	modArg generated.CreateModuleParams,
	verArg generated.CreateModuleVersionParams,
) (generated.Module, generated.ModuleVersion, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	// Defer rollback: no-op after Commit succeeds (returns ErrTxClosed, ignored).
	defer func() { _ = tx.Rollback(ctx) }()

	txQueries := r.queries.WithTx(tx)

	mod, err := txQueries.CreateModule(ctx, modArg)
	if err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	// Ensure the version points at the freshly created module.
	verArg.ModuleID = mod.ID
	ver, err := txQueries.CreateModuleVersion(ctx, verArg)
	if err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	return mod, ver, nil
}

// ListByDynamicFilter runs a dynamic query built by QueryWrapper.
// Used for ad-hoc filtering that sqlc can't express well (IN-lists, multi-filter,
// pagination). Note: modules has no deleted_at; status-based lifecycle only.
func (r *ModuleRepo) ListByDynamicFilter(ctx context.Context, w *QueryWrapper) ([]generated.Module, error) {
	sql, args, err := w.BuildSQL("SELECT id, name, git_source, module_path, provider, layer, owner_team_id, status, description, created_at, updated_at FROM modules")
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, pgx.RowToStructByName[generated.Module])
}

// ErrModuleVersionAlreadyRegistered: re-registering the same module at the
// same version (same name+git_source+version) is a no-op error with a
// friendly message for the API layer.
var ErrModuleVersionAlreadyRegistered = errors.New("module version already registered")

// RegisterOrBumpVersion registers a module, or — when the (name, git_source)
// already exists — bumps it to a new module_version and switches is_current
// (W24 registry semantics: re-registration = version upgrade, not a 23505).
// Re-registering the SAME version returns ErrModuleVersionAlreadyRegistered.
// The two paths run on separate transactions: a 23505 aborts the first tx in
// Postgres, so the bump path must start a clean one.
func (r *ModuleRepo) RegisterOrBumpVersion(
	ctx context.Context,
	modArg generated.CreateModuleParams,
	verArg generated.CreateModuleVersionParams,
) (generated.Module, generated.ModuleVersion, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := r.queries.WithTx(tx)

	mod, err := q.CreateModule(ctx, modArg)
	if err != nil {
		if !isUniqueViolation(err) {
			return generated.Module{}, generated.ModuleVersion{}, err
		}
		// Module exists (name+git_source) → version bump on a clean tx.
		_ = tx.Rollback(ctx)
		return r.bumpVersion(ctx, modArg, verArg)
	}

	ver, err := insertVersion(ctx, tx, q, mod.ID, verArg)
	if err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	return mod, ver, nil
}

// bumpVersion loads the existing (name, git_source) module and appends a new
// current version on its own transaction.
func (r *ModuleRepo) bumpVersion(
	ctx context.Context,
	modArg generated.CreateModuleParams,
	verArg generated.CreateModuleVersionParams,
) (generated.Module, generated.ModuleVersion, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := r.queries.WithTx(tx)

	var mod generated.Module
	err = tx.QueryRow(ctx,
		`SELECT id, name, git_source, module_path, provider, layer, owner_team_id, status, description, created_at, updated_at
		 FROM modules WHERE name = $1 AND git_source = $2 AND deleted_at IS NULL`, modArg.Name, modArg.GitSource).
		Scan(&mod.ID, &mod.Name, &mod.GitSource, &mod.ModulePath, &mod.Provider, &mod.Layer,
			&mod.OwnerTeamID, &mod.Status, &mod.Description, &mod.CreatedAt, &mod.UpdatedAt)
	if err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	ver, err := insertVersion(ctx, tx, q, mod.ID, verArg)
	if err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return generated.Module{}, generated.ModuleVersion{}, err
	}
	return mod, ver, nil
}

// insertVersion creates the version row (mapping 23505 → the friendly
// sentinel) and switches is_current when requested.
func insertVersion(
	ctx context.Context,
	tx pgx.Tx,
	q *generated.Queries,
	moduleID int64,
	verArg generated.CreateModuleVersionParams,
) (generated.ModuleVersion, error) {
	verArg.ModuleID = moduleID
	ver, err := q.CreateModuleVersion(ctx, verArg)
	if err != nil {
		if isUniqueViolation(err) {
			return generated.ModuleVersion{}, ErrModuleVersionAlreadyRegistered
		}
		return generated.ModuleVersion{}, err
	}
	if verArg.IsCurrent {
		if _, err := tx.Exec(ctx, `UPDATE module_versions SET is_current = FALSE WHERE module_id = $1 AND id <> $2`, moduleID, ver.ID); err != nil {
			return generated.ModuleVersion{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE module_versions SET is_current = TRUE WHERE id = $1`, ver.ID); err != nil {
			return generated.ModuleVersion{}, err
		}
		ver.IsCurrent = true
	}
	return ver, nil
}

// isUniqueViolation reports a Postgres 23505.
func isUniqueViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState() == "23505"
	}
	return false
}
