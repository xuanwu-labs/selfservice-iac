// lifecycle_inventory_test.go: pins RecordStackInventory (D48/D49, task 4.5):
// the sanitized inventory lands on the EXACT stacks row RecordStack created
// (same stack identity), inventory_captured_at + last_request_id are stamped,
// a re-registration (RecordStack upsert) must NOT clear stored inventory, and
// persisting without a stacks row fails loudly instead of no-oping.
//
// Requires Docker (testcontainers PG); skipped in -short mode and on
// Docker-less machines by pkg/db.New (t.Skipf with the reason).
package repo

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

// seedInventoryStack seeds the FK chain (team -> module -> module_version ->
// catalog_item) and returns the catalog item ID. It also initialises the id
// generator: RecordStack mints the stack id with snowflake.
func seedInventoryStack(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	require.NoError(t, utils.Init(0, 0))
	var cid int64
	err := pool.QueryRow(context.Background(), `
		WITH tm AS (
			INSERT INTO teams (id, name, slug, kind) VALUES (930000000001, 'inv-team', 'inv-team', 'platform')
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name RETURNING id
		), m AS (
			INSERT INTO modules (id, name, git_source, module_path, provider, owner_team_id)
			VALUES (930000000002, 'inv-mod', 'http://git.example/x.git', 'atomic/inv', 'aliyun', (SELECT id FROM tm))
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name RETURNING id
		), mv AS (
			INSERT INTO module_versions (id, module_id, version, commit_sha)
			VALUES (930000000003, (SELECT id FROM m), 'v0.0.1', 'cafe')
			ON CONFLICT (id) DO UPDATE SET version = EXCLUDED.version RETURNING id
		)
		INSERT INTO catalog_items (id, module_version_id, display_name, layer_logical_id, owner_team_id)
		VALUES (930000000004, (SELECT id FROM mv), 'INV Item', 'global', (SELECT id FROM tm))
		ON CONFLICT (id) DO UPDATE SET display_name = EXCLUDED.display_name
		RETURNING id`).Scan(&cid)
	require.NoError(t, err)
	return cid
}

func inventoryRequest(cid int64) generated.Request {
	pin := "abc123def"
	return generated.Request{
		ID:            930000001001,
		CatalogItemID: cid,
		EnvID:         "dev",
		TenantID:      "",
		TeamID:        930000000001,
		PinnedCommit:  &pin,
	}
}

func TestRecordStackInventory_PersistsOntoRecordedStack(t *testing.T) {
	pool := db.New(t)
	r := NewLifecycleRepo(pool, "")

	cid := seedInventoryStack(t, pool)
	req := inventoryRequest(cid)

	require.NoError(t, r.RecordStack(context.Background(), req))

	// The pipeline persists a request before any stack exists; that row is
	// what stacks.last_request_id points at (migration 024 added the FK).
	_, err := pool.Exec(context.Background(), `
		INSERT INTO requests (id, catalog_item_id, env_id, tenant_id, team_id, requester_id,
		                      form_hash, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, 'alice', 'hash', 'idem-930')`,
		req.ID, req.CatalogItemID, req.EnvID, req.TenantID, req.TeamID)
	require.NoError(t, err, "seed the request row")

	outputs := []byte(`[{"name":"vpc_id","value":"vpc-1","sensitive":false},{"name":"db_password","value":"","sensitive":true}]`)
	resources := []byte(`[{"type":"alicloud_vpc","name":"main","module":"","index":"","attributes":{"id":"vpc-1"}}]`)
	require.NoError(t, r.RecordStackInventory(context.Background(), req, outputs, resources))

	var storedOutputs, storedResources []byte
	var capturedValid bool
	var lastRequestID *int64
	err = pool.QueryRow(context.Background(),
		`SELECT outputs_json, resources_json, inventory_captured_at IS NOT NULL AS captured_valid, last_request_id
		 FROM stacks WHERE stack_id = $1`,
		"global-inv-item-platform-default-dev").Scan(&storedOutputs, &storedResources, &capturedValid, &lastRequestID)
	require.NoError(t, err, "inventory must land on the RecordStack-created row")

	assert.JSONEq(t, string(outputs), string(storedOutputs))
	assert.JSONEq(t, string(resources), string(storedResources))
	assert.True(t, capturedValid, "inventory_captured_at must be stamped")
	require.NotNil(t, lastRequestID)
	assert.Equal(t, req.ID, *lastRequestID)

	// Re-registration (RecordStack upsert) must NOT clear the inventory —
	// ON CONFLICT DO UPDATE only touches pinned_commit + updated_at.
	require.NoError(t, r.RecordStack(context.Background(), req))
	err = pool.QueryRow(context.Background(),
		`SELECT outputs_json FROM stacks WHERE stack_id = $1`,
		"global-inv-item-platform-default-dev").Scan(&storedOutputs)
	require.NoError(t, err)
	assert.JSONEq(t, string(outputs), string(storedOutputs), "re-registration cleared the inventory")
}

func TestRecordStackInventory_WithoutStackRowFails(t *testing.T) {
	pool := db.New(t)
	r := NewLifecycleRepo(pool, "")

	cid := seedInventoryStack(t, pool)
	req := inventoryRequest(cid) // RecordStack deliberately NOT called

	err := r.RecordStackInventory(context.Background(), req, []byte(`[]`), []byte(`[]`))
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "no stacks row"),
		"error must say the stacks row is missing, got: %v", err)
}
