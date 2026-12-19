// Package repo — module_sources.go: hand-written SQL over module_sources.
//
// Like credentials, this table is small and has set-default semantics that
// are awkward to express in sqlc, so it lives outside the generated layer.
package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
)

// ModuleSource is a row of module_sources. CredentialID is *int64 so NULL maps
// to nil (public repo).
type ModuleSource struct {
	ID            int64
	Name          string
	GitURL        string
	DefaultBranch string
	CredentialID  *int64
	IsDefault     bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// ModuleSourceRepo wraps the module_sources table.
type ModuleSourceRepo struct {
	pool *pgxpool.Pool
}

// NewModuleSourceRepo constructs a ModuleSourceRepo.
func NewModuleSourceRepo(pool *pgxpool.Pool) *ModuleSourceRepo {
	return &ModuleSourceRepo{pool: pool}
}

// UpsertParams is the input to Upsert. If ID is 0 a new row is created;
// otherwise the row with that ID is updated. When IsDefault is true, all
// other rows are first cleared (singleton default enforced).
type UpsertParams struct {
	ID            int64 // 0 = create
	Name          string
	GitURL        string
	DefaultBranch string
	CredentialID  *int64 // nil = public repo
	IsDefault     bool
}

// ErrModuleSourceNotFound is returned by Get/Delete when no row matches.
var ErrModuleSourceNotFound = errors.New("module_sources: not found")

// Upsert creates or updates a module_source, enforcing the singleton default
// invariant in a single transaction.
func (r *ModuleSourceRepo) Upsert(ctx context.Context, p UpsertParams) (ModuleSource, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ModuleSource{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if p.IsDefault {
		// Singleton: clear other rows first so the UNIQUE-ish invariant holds.
		if _, err := tx.Exec(ctx, `UPDATE module_sources SET is_default = FALSE`); err != nil {
			return ModuleSource{}, fmt.Errorf("module_sources: clear defaults: %w", err)
		}
	}

	if p.ID == 0 {
		id := utils.GenerateID()
		const q = `INSERT INTO module_sources
		    (id, name, git_url, default_branch, credential_id, is_default)
		    VALUES ($1, $2, $3, $4, $5, $6)
		    RETURNING id, name, git_url, default_branch, credential_id, is_default, created_at, updated_at`
		row := tx.QueryRow(ctx, q, id, p.Name, p.GitURL, p.DefaultBranch, p.CredentialID, p.IsDefault)
		ms, err := scanModuleSource(row)
		if err != nil {
			return ModuleSource{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return ModuleSource{}, err
		}
		return ms, nil
	}

	const q = `UPDATE module_sources SET
	    name = $2, git_url = $3, default_branch = $4, credential_id = $5, is_default = $6
	    WHERE id = $1
	    RETURNING id, name, git_url, default_branch, credential_id, is_default, created_at, updated_at`
	row := tx.QueryRow(ctx, q, p.ID, p.Name, p.GitURL, p.DefaultBranch, p.CredentialID, p.IsDefault)
	ms, err := scanModuleSource(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ModuleSource{}, ErrModuleSourceNotFound
		}
		return ModuleSource{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ModuleSource{}, err
	}
	return ms, nil
}

// List returns all module sources, default first then by name.
func (r *ModuleSourceRepo) List(ctx context.Context) ([]ModuleSource, error) {
	const q = `SELECT id, name, git_url, default_branch, credential_id, is_default, created_at, updated_at
	           FROM module_sources
	           ORDER BY is_default DESC, name ASC`
	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ModuleSource, error) {
		return scanModuleSource(row)
	})
}

// Get returns a single module source by id.
func (r *ModuleSourceRepo) Get(ctx context.Context, id int64) (ModuleSource, error) {
	const q = `SELECT id, name, git_url, default_branch, credential_id, is_default, created_at, updated_at
	           FROM module_sources WHERE id = $1`
	return scanModuleSource(r.pool.QueryRow(ctx, q, id))
}

// GetDefault returns the module source marked is_default, if any.
func (r *ModuleSourceRepo) GetDefault(ctx context.Context) (ModuleSource, error) {
	const q = `SELECT id, name, git_url, default_branch, credential_id, is_default, created_at, updated_at
	           FROM module_sources WHERE is_default = TRUE LIMIT 1`
	return scanModuleSource(r.pool.QueryRow(ctx, q))
}

// Delete removes a module source by id.
func (r *ModuleSourceRepo) Delete(ctx context.Context, id int64) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM module_sources WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrModuleSourceNotFound
	}
	return nil
}

func scanModuleSource(row pgx.Row) (ModuleSource, error) {
	var m ModuleSource
	err := row.Scan(&m.ID, &m.Name, &m.GitURL, &m.DefaultBranch,
		&m.CredentialID, &m.IsDefault, &m.CreatedAt, &m.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ModuleSource{}, ErrModuleSourceNotFound
		}
		return ModuleSource{}, err
	}
	return m, nil
}
