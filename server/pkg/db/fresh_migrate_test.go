package db_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
)

// TestNew_FreshDatabaseIsMigratedAndSeeded pins that the goose chain applies
// to an EMPTY database and leaves its seed rows behind. The chain had drifted
// from the databases it had already run on: migration 013 was edited after it
// was applied and its tenant seed stopped matching the partial unique index
// on tenants.tenant_logical_id, so every database test failed while the
// template was built. Existing databases never noticed, because goose does
// not re-run a version it has already recorded.
//
// Requires Docker (DOCKER_HOST). Skipped in -short mode.
func TestNew_FreshDatabaseIsMigratedAndSeeded(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping DB-dependent test in -short mode (needs Docker via DOCKER_HOST)")
	}

	pool := db.New(t)
	ctx := context.Background()

	var tenants int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM tenants WHERE tenant_logical_id = 'platform-default'`).Scan(&tenants))
	assert.Equal(t, 1, tenants, "migration 013 seeds the default tenant exactly once")
}
