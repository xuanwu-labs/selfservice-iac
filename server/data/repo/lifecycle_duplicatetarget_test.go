// lifecycle_duplicatetarget_test.go: DB-backed tests for the duplicate-target
// lookups (seam E) — the SINGLE implementation in duplicatetarget.go that the
// API layer also calls (no inline copy in the handler). These need Docker for
// the test Postgres container; they skip explicitly when Docker is unavailable
// (or in -short mode).
package repo

import (
	"context"
	"os/exec"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
)

// skipWithoutDB skips DB-backed tests with an explicit reason on hosts
// without Docker (db.New would otherwise try to start a container and fail).
func skipWithoutDB(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping DB test in -short mode")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not available on this host: DB-backed duplicate-target lookup tests cannot run")
	}
}

// seedTargetChain inserts the team → module → module_version → catalog_item
// FK chain (same shape as lifecycle_recordstack_test.go) and returns the
// catalog item id + team id. tag makes ids unique per test.
func seedTargetChain(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tag string) (int64, int64) {
	t.Helper()
	var cid, tid int64
	err := pool.QueryRow(ctx, `
		WITH tm AS (
			INSERT INTO teams (id, name, slug)
			VALUES (930000000001, 'dup-team-' || $1, 'dup-team-' || $1)
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name RETURNING id
		), m AS (
			INSERT INTO modules (id, name, git_source, module_path, provider, owner_team_id)
			VALUES (930000000002, 'dup-mod-' || $1, 'http://git.example/x.git', 'atomic/dup-' || $1, 'aliyun',
			        (SELECT id FROM tm))
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name RETURNING id
		), mv AS (
			INSERT INTO module_versions (id, module_id, version, commit_sha)
			VALUES (930000000003, (SELECT id FROM m), 'v0.0.1', 'cafe')
			ON CONFLICT (id) DO UPDATE SET version = EXCLUDED.version RETURNING id
		)
		INSERT INTO catalog_items (id, module_version_id, display_name, layer_logical_id)
		VALUES (930000000004, (SELECT id FROM mv), 'Dup Item', 'global')
		ON CONFLICT (id) DO UPDATE SET display_name = EXCLUDED.display_name
		RETURNING id, (SELECT id FROM tm)`, tag).Scan(&cid, &tid)
	require.NoError(t, err)
	return cid, tid
}

func TestHasStackForTarget(t *testing.T) {
	skipWithoutDB(t)
	pool := db.New(t)
	ctx := context.Background()
	cid, tid := seedTargetChain(t, ctx, pool, "t1")

	exists, err := HasStackForTarget(ctx, pool, cid, "prod", "platform-default", tid)
	require.NoError(t, err)
	assert.False(t, exists, "fresh target has no stack")

	// Deploy one stack for (catalog item, prod, platform-default, team).
	_, err = pool.Exec(ctx, `
		INSERT INTO stacks (id, catalog_item_id, owner_team_id, layer, component, env,
		                    tenant_id, stack_id, repo_path, state_key)
		VALUES (930000000010, $1, $2, 'global', 'vpc', 'prod', 'platform-default',
		        'global-platform-default-dup-team-t1-vpc-prod',
		        'global/platform-default/dup-team-t1/vpc-prod',
		        'global/platform-default/dup-team-t1/vpc-prod')`, cid, tid)
	require.NoError(t, err)

	exists, err = HasStackForTarget(ctx, pool, cid, "prod", "platform-default", tid)
	require.NoError(t, err)
	assert.True(t, exists, "same quadruple must be detected as duplicate")

	exists, err = HasStackForTarget(ctx, pool, cid, "staging", "platform-default", tid)
	require.NoError(t, err)
	assert.False(t, exists, "a different env is a different target")
}

func TestInflightRequestIDForTarget(t *testing.T) {
	skipWithoutDB(t)
	pool := db.New(t)
	ctx := context.Background()
	cid, tid := seedTargetChain(t, ctx, pool, "t2")

	_, found, err := InflightRequestIDForTarget(ctx, pool, cid, "prod", "platform-default", tid)
	require.NoError(t, err)
	assert.False(t, found, "no request yet")

	// An in-flight request for the target blocks.
	_, err = pool.Exec(ctx, `
		INSERT INTO requests (id, catalog_item_id, env_id, tenant_id, team_id, requester_id,
		                      form_hash, idempotency_key, status)
		VALUES (930000000020, $1, 'prod', 'platform-default', $2, 'user-a', 'h1', 'k1', 'generating')`,
		cid, tid)
	require.NoError(t, err)

	id, found, err := InflightRequestIDForTarget(ctx, pool, cid, "prod", "platform-default", tid)
	require.NoError(t, err)
	require.True(t, found)
	assert.EqualValues(t, 930000000020, id)

	// Failed, cancelled, succeeded terminal requests must NOT block.
	for _, st := range []string{"failed_terminal", "cancelled", "succeeded", "failed_retryable"} {
		_, err = pool.Exec(ctx, `UPDATE requests SET status = $1 WHERE id = 930000000020`, st)
		require.NoError(t, err)
		_, found, err = InflightRequestIDForTarget(ctx, pool, cid, "prod", "platform-default", tid)
		require.NoError(t, err, "status %s", st)
		assert.False(t, found, "status %s must not block re-creation", st)
	}
}
