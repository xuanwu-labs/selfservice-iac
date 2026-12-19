// Package repo: duplicatetarget.go — the SINGLE implementation of the
// duplicate-target lookups (W33 / seam E). The CreateRequest handler calls
// these directly with its pool, so the tested code and the production code
// are the same SQL — there is no inline copy in api/connect/lifecycle.go.
//
// The stack path is deterministic on (catalog item, env, tenant, team) per
// PathGenerator, so an existing stack or an in-flight request for the same
// quadruple means a new request would collide on the same repo dir / state
// key.
package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// RowQuerier is the minimal query surface these lookups need. *pgxpool.Pool
// and *pgx.Tx both satisfy it, so callers can run the checks inside a
// transaction without this package depending on pgxpool.
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// HasStackForTarget reports whether a deployed stack already exists for the
// (catalog item, env, tenant, team) quadruple. The API layer runs this BEFORE
// inserting a request.
func HasStackForTarget(ctx context.Context, q RowQuerier, catalogItemID int64, env, tenantID string, teamID int64) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM stacks WHERE catalog_item_id = $1 AND env = $2 AND tenant_id = $3 AND owner_team_id = $4)`,
		catalogItemID, env, tenantID, teamID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("lifecycle: check stack existence: %w", err)
	}
	return exists, nil
}

// inflightStatuses are the non-terminal, non-failed request statuses that
// occupy a deployment target. Mirrors getRequestByIdempotencyKey's in-flight
// set (api/connect/lifecycle.go) minus 'succeeded' (succeeded requests are
// covered by the stacks check); failed_retryable / failed_terminal /
// rejected / cancelled / expired must NOT block re-creation.
const inflightStatuses = `'submitted', 'pending_admission', 'generating', 'planning',
	'plan_ready', 'pending_approval', 'applying', 'reconciling',
	'reconcile_pending', 'waiting_manual'`

// InflightRequestIDForTarget returns the newest request occupying the
// (catalog item, env, tenant, team) target that is still in flight, or
// found=false when the target is free.
func InflightRequestIDForTarget(ctx context.Context, q RowQuerier, catalogItemID int64, env, tenantID string, teamID int64) (int64, bool, error) {
	var id int64
	err := q.QueryRow(ctx,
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
