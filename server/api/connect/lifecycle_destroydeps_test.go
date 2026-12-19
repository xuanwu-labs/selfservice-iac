// lifecycle_destroydeps_test.go: pins the W18 destroy dependency gate —
// destroying a stack that deployed downstream stacks depend on must be
// BLOCKED with a list of the downstream stacks (the cloud-side
// DependencyViolation would otherwise surface only mid-destroy, after a
// long hang).
package connect

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	lifecyclev1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/lifecycle"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
)

// seedDestroyChain creates module vpc + vswitch (vswitch depends on vpc),
// publishes both, and deploys stacks for both in dev.
func seedDestroyChain(t *testing.T, pool *pgxpool.Pool, deployVswitch bool) (vpcStackID, vswitchStackID int64) {
	t.Helper()
	ctx := context.Background()
	// Reuse the idempotent seed chain helper shape from the idempotency test.
	var mvVPC, mvVSW int64
	stmts := []string{
		`INSERT INTO teams (id, name, slug, kind) VALUES (940000000001, 'dep-team', 'dep-team', 'platform')
		 ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name`,
		`INSERT INTO modules (id, name, git_source, module_path, provider, owner_team_id)
		 VALUES (940000000002, 'vpc', 'http://g.example/x.git', 'atomic/vpc', 'aliyun', 940000000001)
		 ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name`,
		`INSERT INTO modules (id, name, git_source, module_path, provider, owner_team_id)
		 VALUES (940000000003, 'vswitch', 'http://g.example/x.git', 'atomic/vswitch', 'aliyun', 940000000001)
		 ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name`,
		`INSERT INTO module_versions (id, module_id, version, commit_sha)
		 VALUES (940000000004, 940000000002, 'v1', 'aaaa')
		 ON CONFLICT (id) DO UPDATE SET version = EXCLUDED.version`,
		`INSERT INTO module_versions (id, module_id, version, commit_sha)
		 VALUES (940000000005, 940000000003, 'v1', 'bbbb')
		 ON CONFLICT (id) DO UPDATE SET version = EXCLUDED.version`,
		`INSERT INTO module_dependencies (id, module_version_id, variable_name, depends_on_layer, depends_on_module, output_key, required)
		 VALUES (940000000006, 940000000005, 'vpc_id', 'global', 'vpc', 'vpc_id', true)
		 ON CONFLICT (id) DO UPDATE SET variable_name = EXCLUDED.variable_name`,
		`INSERT INTO catalog_items (id, module_version_id, display_name, layer_logical_id, owner_team_id)
		 VALUES (940000000007, 940000000004, 'VPC', 'global', 940000000001)
		 ON CONFLICT (id) DO UPDATE SET display_name = EXCLUDED.display_name`,
		`INSERT INTO catalog_items (id, module_version_id, display_name, layer_logical_id, owner_team_id)
		 VALUES (940000000008, 940000000005, 'VSwitch', 'global', 940000000001)
		 ON CONFLICT (id) DO UPDATE SET display_name = EXCLUDED.display_name`,
		`INSERT INTO stacks (id, stack_id, catalog_item_id, layer, component, env, owner_team_id,
		                   repo_path, state_key, terramate_tags_json, pinned_commit, migration_status, version, created_at, updated_at)
		 VALUES (940000000009, 'global-vpc-platform-default-dev', 940000000007, 'global', 'vpc', 'dev', 940000000001,
		         'global/vpc-platform-default-dev', 'global/vpc-platform-default-dev', '[]', 'dead0001', 'stable', 0, now(), now())
		 ON CONFLICT (stack_id) DO NOTHING`,
	}
	for _, q := range stmts {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("seed: %v\nsql: %s", err, q)
		}
	}
	if deployVswitch {
		if _, err := pool.Exec(ctx, `INSERT INTO stacks
			(id, stack_id, catalog_item_id, layer, component, env, owner_team_id,
			 repo_path, state_key, terramate_tags_json, pinned_commit, migration_status, version, created_at, updated_at)
			VALUES (940000000010, 'global-vswitch-platform-default-dev', 940000000008, 'global', 'vswitch', 'dev', 940000000001,
			        'global/vswitch-platform-default-dev', 'global/vswitch-platform-default-dev', '[]', 'dead0002', 'stable', 0, now(), now())
			ON CONFLICT (stack_id) DO NOTHING`); err != nil {
			t.Fatalf("seed vswitch stack: %v", err)
		}
	}
	_ = mvVPC
	_ = mvVSW
	return 940000000009, 940000000010
}

// Destroying the VPC while the VSwitch (which declares vpc_id ← vpc) is
// still deployed must fail with the downstream stack named.
func TestDestroyStack_BlockedByDownstream(t *testing.T) {
	pool := db.New(t)
	h := NewLifecycleHandler(pool, nil, nil)
	vpcStackID, _ := seedDestroyChain(t, pool, true)

	_, err := h.DestroyStack(context.Background(), connect.NewRequest(&lifecyclev1.DestroyStackRequest{
		StackId: itoa(vpcStackID),
	}))
	if err == nil {
		t.Fatal("destroy must be blocked while a downstream stack is deployed")
	}
	msg := err.Error()
	if !strings.Contains(msg, "vswitch") {
		t.Errorf("block message must name the downstream stack, got: %s", msg)
	}
	if !strings.Contains(err.Error(), "failed_precondition") && !strings.Contains(strings.ToLower(msg), "precondition") {
		t.Errorf("expected failed_precondition class error, got: %v", err)
	}
}

// With the downstream stack gone (row deleted — i.e. destroyed first), the
// gate passes; the destroy then proceeds to the worktree/terraform stage.
// We stop at that boundary here by leaving destroy collaborators unwired:
// the gate must NOT be what fails.
func TestDestroyStack_GatePassesWithoutDownstream(t *testing.T) {
	pool := db.New(t)
	h := NewLifecycleHandler(pool, nil, nil)
	vpcStackID, _ := seedDestroyChain(t, pool, false)

	_, err := h.DestroyStack(context.Background(), connect.NewRequest(&lifecyclev1.DestroyStackRequest{
		StackId: itoa(vpcStackID),
	}))
	if err == nil {
		t.Fatal("expected failure (destroy collaborators not wired), but NOT the dependency gate")
	}
	if strings.Contains(err.Error(), "downstream") || strings.Contains(err.Error(), "先销毁") {
		t.Fatalf("dependency gate fired although no downstream is deployed: %v", err)
	}
}

// The dependency gate runs before the node check: a caller that confirmed
// the component name still learns which stacks to destroy first, even on a
// node that cannot run a destroy.
func TestDestroyStack_GateRunsBeforeNodeCheck(t *testing.T) {
	pool := db.New(t)
	h := NewLifecycleHandler(pool, nil, nil)
	vpcStackID, _ := seedDestroyChain(t, pool, true)

	_, err := h.DestroyStack(context.Background(), connect.NewRequest(&lifecyclev1.DestroyStackRequest{
		StackId:          itoa(vpcStackID),
		ConfirmComponent: "vpc",
	}))
	if err == nil {
		t.Fatal("destroy must be blocked while a downstream stack is deployed")
	}
	if msg := err.Error(); !strings.Contains(msg, "先销毁") || strings.Contains(msg, "not configured") {
		t.Fatalf("the dependency gate must answer before the node check, got: %v", err)
	}
}

// The dependency gate protects deployed stacks from losing an upstream they
// still reference, so a destroy whose check could not run is refused instead
// of being executed without it.
func TestDestroyStack_DependencyGateFailsClosed(t *testing.T) {
	ctx := context.Background()
	pool := db.New(t)
	h := NewLifecycleHandler(pool, nil, nil)
	vpcStackID, _ := seedDestroyChain(t, pool, true)
	// Taking the read of module_dependencies away from the connection makes
	// the gate's query fail while every other step stays allowed.
	if _, err := pool.Exec(ctx, `REVOKE SELECT ON module_dependencies FROM CURRENT_USER`); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	_, err := h.DestroyStack(ctx, connect.NewRequest(&lifecyclev1.DestroyStackRequest{
		StackId:          itoa(vpcStackID),
		ConfirmComponent: "vpc",
	}))
	if err == nil {
		t.Fatal("a destroy whose dependency check could not run must be refused")
	}
	if code := connect.CodeOf(err); code != connect.CodeInternal {
		t.Fatalf("want internal, got %v (%v)", code, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM stacks WHERE id = $1`, vpcStackID).Scan(&left); err != nil {
		t.Fatalf("count stacks: %v", err)
	}
	if left != 1 {
		t.Fatalf("the stack must survive a refused destroy, %d rows left", left)
	}
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }
