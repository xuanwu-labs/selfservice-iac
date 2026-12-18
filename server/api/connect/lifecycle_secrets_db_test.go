// lifecycle_secrets_db_test.go: end-to-end CreateRequest seal wiring against
// a REAL Postgres (D51). Needs Docker via DOCKER_HOST — db.New(t) skips in
// -short mode ("skipping DB test in -short mode"), which is the documented
// skip for machines without Docker; CI runs it for real.
//
// Covers the glue the pure seams cannot: the catalog-item read (contract
// join), the allowlist rejection placed after the __upstream_* merge, the
// sealed JSON reaching requests.form_values_json while form_hash stays
// plaintext-based, and GetRequest blanking the sealed value.
package connect

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/orchestrator"
	lifecyclev1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/lifecycle"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
)

// shortCircuitStore makes Pipeline.Execute return immediately (terminal
// status) so the handler test drives ONLY the CreateRequest insert path —
// no workspace, codegen or runner collaborators needed.
type shortCircuitStore struct{}

func (s *shortCircuitStore) GetRequest(_ context.Context, id int64) (orchestrator.Request, error) {
	return orchestrator.Request{ID: id, Status: orchestrator.StatusFailedTerminal}, nil
}
func (s *shortCircuitStore) UpdateStatus(_ context.Context, _ int64, _ string, _ int32) error {
	return nil
}
func (s *shortCircuitStore) UpdatePinnedCommit(_ context.Context, _ int64, _ string, _ int32) error {
	return nil
}
func (s *shortCircuitStore) UpdateResolvedParams(_ context.Context, _ int64, _ []byte) error {
	return nil
}

func TestCreateRequest_DB_SealsSensitiveValues(t *testing.T) {
	pool := db.New(t) // skips in -short (needs Docker); CI runs against testcontainers PG
	ctx := context.Background()

	// CreateRequest mints the request id with snowflake.
	require.NoError(t, utils.Init(0, 0))

	h := NewLifecycleHandler(pool, orchestrator.NewPipeline(
		nil, nil, nil, &shortCircuitStore{}, nil, nil, nil, nil, nil, nil, nil,
	), nil)
	box := newSealTestBox(t)
	h.SetSecretBox(box)

	// Seed the FK chain; the contract carries a sensitive password variable
	// and the form schema exposes it as a password field.
	var cid int64
	err := pool.QueryRow(ctx, `
		WITH tm AS (
			INSERT INTO teams (id, name, slug, kind)
			VALUES (920000000001, 'seal-team', 'seal-team', 'platform')
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name RETURNING id
		), m AS (
			INSERT INTO modules (id, name, git_source, module_path, provider, owner_team_id)
			VALUES (920000000002, 'seal-mod', 'http://git.example/x.git', 'atomic/seal', 'aliyun',
			        (SELECT id FROM tm))
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name RETURNING id
		), mv AS (
			INSERT INTO module_versions (id, module_id, version, commit_sha, variables_contract_json)
			VALUES (920000000003, (SELECT id FROM m), 'v0.0.1', 'deadbeef',
			        '{"variables":[
			          {"name":"instance_type","type":"string","sensitive":false,"required":true},
			          {"name":"password","type":"string","sensitive":true,"required":true}
			        ]}'::jsonb)
			ON CONFLICT (id) DO UPDATE SET version = EXCLUDED.version RETURNING id
		)
		INSERT INTO catalog_items (id, module_version_id, display_name, form_schema_json, owner_team_id)
		VALUES (920000000004, (SELECT id FROM mv), 'Seal Item',
		        '{"type":"object","required":["instance_type","password"],"properties":{
		          "instance_type":{"type":"string"},
		          "password":{"type":"string","writeOnly":true,"ui:widget":"password"}
		        }}'::jsonb, (SELECT id FROM tm))
		ON CONFLICT (id) DO UPDATE SET display_name = EXCLUDED.display_name
		RETURNING id`).Scan(&cid)
	require.NoError(t, err, "seed FK chain")

	create := func(formValues map[string]string, upstream map[string]string) (*connect.Response[lifecyclev1.CreateRequestResponse], error) {
		req := connect.NewRequest(&lifecyclev1.CreateRequestRequest{
			CatalogItemId:          "920000000004",
			TeamId:                 "920000000001",
			EnvId:                  "dev",
			TenantId:               "platform-default",
			FormValues:             formValues,
			SelectedUpstreamStacks: upstream,
		})
		return h.CreateRequest(ctx, req)
	}

	// 1. Happy path: filled password is sealed in the row, hash stays plaintext.
	resp, err := create(map[string]string{
		"instance_type": "ecs.g7.large",
		"password":      "Fake-Plaintext-password",
	}, nil)
	require.NoError(t, err, "CreateRequest should succeed")
	require.NotNil(t, resp.Msg.Request)

	var storedForm string
	var storedHash string
	err = pool.QueryRow(ctx,
		`SELECT form_values_json, form_hash FROM requests WHERE id = $1`,
		resp.Msg.Request.Id).Scan(&storedForm, &storedHash)
	require.NoError(t, err)
	assert.Contains(t, storedForm, "secbox:v1:", "persisted form_values_json must carry the sealed envelope")
	assert.NotContains(t, storedForm, "Fake-Plaintext-password", "plaintext must not reach the row")
	assert.Equal(t, resp.Msg.Request.FormHash, storedHash)

	// The hash equals the PLAINTEXT encoding (idempotency semantics unchanged).
	wantHash := ""
	_, wantHash, err = encodeFormValues(map[string]string{
		"instance_type": "ecs.g7.large",
		"password":      "Fake-Plaintext-password",
	})
	require.NoError(t, err)
	assert.Equal(t, wantHash, storedHash)

	// 2. GetRequest blanks the sealed value.
	getResp, err := h.GetRequest(ctx, connect.NewRequest(&lifecyclev1.GetRequestRequest{
		RequestId: resp.Msg.Request.Id,
	}))
	require.NoError(t, err)
	assert.Equal(t, "", getResp.Msg.Request.FormValues["password"], "no echo: sealed values return empty")
	assert.Equal(t, "ecs.g7.large", getResp.Msg.Request.FormValues["instance_type"])

	// 3. Allowlist: an undeclared key is rejected with SCHEMA_INVALID.
	_, err = create(map[string]string{
		"instance_type": "ecs.g7.large",
		"password":      "Fake-Plaintext-password",
		"evil_key":      "bypass-attempt",
	}, nil)
	require.Error(t, err, "undeclared form keys must be rejected")
	assert.Contains(t, err.Error(), "evil_key")

	// 4. Upstream selection keys (platform-merged __upstream_*) are allowed.
	// Another environment: the first request is still in flight on dev, and
	// the duplicate-request guard (D47) would refuse a second one there.
	resp2, err := h.CreateRequest(ctx, connect.NewRequest(&lifecyclev1.CreateRequestRequest{
		CatalogItemId:          "920000000004",
		TeamId:                 "920000000001",
		EnvId:                  "test",
		TenantId:               "platform-default",
		FormValues:             map[string]string{"instance_type": "ecs.g7.large", "password": "Fake-Plaintext-password"},
		SelectedUpstreamStacks: map[string]string{"vpc_id": "stack-123"},
	}))
	require.NoError(t, err, "__upstream_* keys are platform-merged and must pass the allowlist")
	require.NotNil(t, resp2.Msg.Request)

	// 5. No wired box + filled sensitive value → hard error, no plaintext row.
	hNoBox := NewLifecycleHandler(pool, orchestrator.NewPipeline(
		nil, nil, nil, &shortCircuitStore{}, nil, nil, nil, nil, nil, nil, nil,
	), nil)
	_, err = hNoBox.CreateRequest(ctx, connect.NewRequest(&lifecyclev1.CreateRequestRequest{
		CatalogItemId: "920000000004",
		TeamId:        "920000000001",
		EnvId:         "dev",
		TenantId:      "platform-default",
		FormValues: map[string]string{
			"instance_type": "ecs.g7.large",
			"password":      "Fake-Plaintext-password",
		},
	}))
	require.Error(t, err, "filled sensitive value with no wired Box must fail loudly")
	var count int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM requests WHERE form_values_json::text LIKE '%Fake-Plaintext-password%'`).Scan(&count))
	assert.Zero(t, count, "no request row may ever contain the plaintext")
}
