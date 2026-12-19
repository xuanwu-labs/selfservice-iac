// lifecycle_recordstack_test.go: pins the RecordStack INSERT shape (W17
// audit finding #4). The W13 D26 patch added layer_rule_set_version_id to
// the column list but not to VALUES — every RecordStack since failed
// silently (swallowed by the pipeline), so applied stacks never appeared in
// the inventory.
package repo

import (
	"context"
	"testing"

	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

func TestRecordStack_InsertsRowAndPinsRuleSet(t *testing.T) {
	pool := db.New(t)
	r := NewLifecycleRepo(pool, "")
	// RecordStack mints the stack id with snowflake.
	if err := utils.Init(0, 0); err != nil {
		t.Fatalf("snowflake init: %v", err)
	}

	// Seed the FK chain: team → module → module_version → catalog_item.
	var cid int64
	err := pool.QueryRow(context.Background(), `
		WITH tm AS (
			INSERT INTO teams (id, name, slug, kind) VALUES (920000000001, 'rs-team', 'rs-team', 'platform')
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name RETURNING id
		), m AS (
			INSERT INTO modules (id, name, git_source, module_path, provider, owner_team_id)
			VALUES (920000000002, 'rs-mod', 'http://git.example/x.git', 'atomic/rs', 'aliyun', (SELECT id FROM tm))
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name RETURNING id
		), mv AS (
			INSERT INTO module_versions (id, module_id, version, commit_sha)
			VALUES (920000000003, (SELECT id FROM m), 'v0.0.1', 'cafe')
			ON CONFLICT (id) DO UPDATE SET version = EXCLUDED.version RETURNING id
		)
		INSERT INTO catalog_items (id, module_version_id, display_name, layer_logical_id, owner_team_id)
		VALUES (920000000004, (SELECT id FROM mv), 'RS Item', 'global', (SELECT id FROM tm))
		ON CONFLICT (id) DO UPDATE SET display_name = EXCLUDED.display_name
		RETURNING id`).Scan(&cid)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	req := generated.Request{
		ID:            920000001001,
		CatalogItemID: cid,
		EnvID:         "dev",
		TenantID:      "",
		TeamID:        920000000001,
	}
	pin := "abc123def"
	req.PinnedCommit = &pin

	// Must NOT error (the column/value mismatch made this fail).
	if err := r.RecordStack(context.Background(), req); err != nil {
		t.Fatalf("RecordStack: %v", err)
	}

	// Row must exist with the DB-template path (tenant segment) and the
	// pinned rule-set version.
	var repoPath string
	var ruleSet int
	err = pool.QueryRow(context.Background(),
		`SELECT repo_path, layer_rule_set_version_id FROM stacks WHERE stack_id = $1`,
		"global-rs-item-platform-default-dev").Scan(&repoPath, &ruleSet)
	if err != nil {
		t.Fatalf("stack row missing (inventory would show nothing): %v", err)
	}
	if repoPath != "global/rs-item-platform-default-dev" {
		t.Errorf("repo_path = %q, want global/rs-item-platform-default-dev (DB template with tenant)", repoPath)
	}
	if ruleSet != 1 {
		t.Errorf("layer_rule_set_version_id = %d, want 1 (D26 pin)", ruleSet)
	}

	// Upsert on the same stack_id must not duplicate.
	if err := r.RecordStack(context.Background(), req); err != nil {
		t.Fatalf("RecordStack upsert: %v", err)
	}
	var n int
	_ = pool.QueryRow(context.Background(),
		`SELECT count(*) FROM stacks WHERE stack_id = $1`, "global-rs-item-platform-default-dev").Scan(&n)
	if n != 1 {
		t.Errorf("upsert produced %d rows, want 1", n)
	}
}
