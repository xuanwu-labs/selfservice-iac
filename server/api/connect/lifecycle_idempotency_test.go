// lifecycle_idempotency_test.go: pins the W13 B5 idempotency contract —
// dedup applies to IN-FLIGHT + succeeded requests only. A failed/terminal
// request with the same form must NOT block re-creation.
package connect

import (
	"context"
	"testing"

	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
)

// For each status, whether an existing request with that status should be
// returned as a dedup hit (blocking re-creation).
var idempotencyStatusExpectations = map[string]bool{
	// in-flight: deduped
	"submitted": true, "pending_admission": true, "generating": true,
	"planning": true, "plan_ready": true, "pending_approval": true,
	"applying": true, "reconciling": true, "reconcile_pending": true,
	"waiting_manual": true,
	// succeeded: deduped (re-requesting a deployed stack returns it)
	"succeeded": true,
	// failed/terminal: MUST be re-creatable (no retry RPC exists)
	"failed_retryable": false, "failed_terminal": false,
	"rejected": false, "cancelled": false, "expired": false,
	"blocked_policy": false,
}

func TestGetRequestByIdempotencyKey_StatusFilter(t *testing.T) {
	pool := db.New(t)
	h := NewLifecycleHandler(pool, nil, nil)
	ctx := context.Background()

	// Seed the FK chain once: team → module → module_version → catalog_item.
	var cid int64
	err := pool.QueryRow(ctx, `
		WITH tm AS (
			INSERT INTO teams (id, name, slug, kind)
			VALUES (910000000001, 'idem-team', 'idem-team', 'platform')
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name
			RETURNING id
		), m AS (
			INSERT INTO modules (id, name, git_source, module_path, provider, owner_team_id)
			VALUES (910000000002, 'idem-mod', 'http://git.example/x.git', 'atomic/idem', 'aliyun',
			        (SELECT id FROM tm))
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name
			RETURNING id
		), mv AS (
			INSERT INTO module_versions (id, module_id, version, commit_sha)
			VALUES (910000000003, (SELECT id FROM m), 'v0.0.1', 'deadbeef')
			ON CONFLICT (id) DO UPDATE SET version = EXCLUDED.version
			RETURNING id
		)
		INSERT INTO catalog_items (id, module_version_id, display_name, owner_team_id)
		VALUES (910000000004, (SELECT id FROM mv), 'Idem Item', (SELECT id FROM tm))
		ON CONFLICT (id) DO UPDATE SET display_name = EXCLUDED.display_name
		RETURNING id`).Scan(&cid)
	if err != nil {
		t.Fatalf("seed FK chain: %v", err)
	}

	i := int64(0)
	for status, wantHit := range idempotencyStatusExpectations {
		status, wantHit := status, wantHit
		i++
		t.Run(status, func(t *testing.T) {
			key := "idem-" + status
			var rid int64
			if err := pool.QueryRow(ctx, `
				INSERT INTO requests (id, catalog_item_id, env_id, tenant_id, team_id,
				                      requester_id, form_hash, status, idempotency_key,
				                      created_at, updated_at)
				VALUES ($1, $2, 'dev', 'platform-default', 910000000001,
				        'idem-user', 'hash', $3, $4, now(), now()) RETURNING id`,
				910000001000+i, cid, status, key).Scan(&rid); err != nil {
				t.Fatalf("seed request(status=%s): %v", status, err)
			}

			got, hit, err := h.getRequestByIdempotencyKey(ctx, key)
			if err != nil {
				t.Fatalf("lookup for status=%s: %v", status, err)
			}
			if hit != wantHit {
				t.Errorf("status=%s: dedup hit=%v, want %v (failed/terminal requests must be re-creatable)", status, hit, wantHit)
			}
			if hit && got.ID != rid {
				t.Errorf("status=%s: returned id=%d, want %d", status, got.ID, rid)
			}
		})
	}
}
