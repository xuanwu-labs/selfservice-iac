// migration_scrub_test.go pins what migration 025 does to rows written before
// sensitive values were sealed (D51, mvp-close-out task 6.9). It needs Docker
// via DOCKER_HOST — db.New(t) skips in -short mode, the documented skip for
// machines without Docker; CI runs it for real.
//
// Regression: the migration looked for sensitive variables by iterating the
// whole contract JSON as an array, but the contract is an object whose
// variable list sits under the "variables" key. It matched nothing, reported
// success and left the plaintext in place.
package connect

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
)

// migrationUp returns the Up section of a migration file as goose runs it
// (annotations stripped), read from the directory the migrate tool embeds.
func migrationUp(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "cmd", "migrate", "migrations", name))
	require.NoError(t, err)
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	_, after, ok := strings.Cut(text, "-- +goose Up\n")
	require.True(t, ok, "no Up section in %s", name)
	body, _, ok := strings.Cut(after, "-- +goose Down")
	require.True(t, ok, "no Down section in %s", name)
	return strings.TrimSpace(body)
}

// TestMigration025_WritesTheSharedPlaceholder pins the spelling the scrub
// migration and the API agree on: the migration writes a fixed placeholder
// over plaintext secrets and the API answers an empty string for it. Both
// copies of the migration are checked against the shared constant, so the
// SQL cannot drift from the Go side unnoticed.
func TestMigration025_WritesTheSharedPlaceholder(t *testing.T) {
	quoted := `'"` + secrets.ScrubbedPlaceholder + `"'::jsonb`
	for _, dir := range []string{"../../cmd/migrate/migrations", "../../pkg/db/migrations"} {
		raw, err := os.ReadFile(filepath.Join(dir, "025_scrub_request_secrets.sql"))
		require.NoError(t, err, dir)
		assert.Contains(t, string(raw), quoted, "%s must replace plaintext with the shared placeholder", dir)
	}
}

func TestMigration025_ScrubsPlaintextSensitiveValues(t *testing.T) {
	pool := db.New(t) // skips in -short (needs Docker); CI runs it against testcontainers PG
	ctx := context.Background()

	// FK chain: one module whose contract flags "password" as sensitive.
	_, err := pool.Exec(ctx, `
		INSERT INTO teams (id, name, slug, kind)
		VALUES (925000000001, 'scrub-team', 'scrub-team', 'platform')
		ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO modules (id, name, git_source, module_path, provider, owner_team_id)
		VALUES (925000000002, 'scrub-mod', 'http://git.example/x.git', 'atomic/scrub', 'aliyun', 925000000001)
		ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO module_versions (id, module_id, version, commit_sha, variables_contract_json)
		VALUES (925000000003, 925000000002, 'v0.0.1', 'deadbeef',
		        '{"variables":[
		          {"name":"instance_type","type":"string","sensitive":false,"required":true},
		          {"name":"password","type":"string","sensitive":true,"required":true}
		        ],"outputs":[]}'::jsonb)
		ON CONFLICT (id) DO UPDATE SET version = EXCLUDED.version`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO catalog_items (id, module_version_id, display_name, form_schema_json, owner_team_id)
		VALUES (925000000004, 925000000003, 'Scrub Item', '{"type":"object"}'::jsonb, 925000000001)
		ON CONFLICT (id) DO UPDATE SET display_name = EXCLUDED.display_name`)
	require.NoError(t, err)

	// A request as stored before sealing existed: the plaintext password in
	// form_values_json, mirrored into the three provenance sub-objects the
	// migration scrubs, with ordinary values beside it and a snapshot key
	// that is not scrubbed.
	const requestID = 925000000005
	_, err = pool.Exec(ctx, `
		INSERT INTO requests (id, catalog_item_id, env_id, tenant_id, team_id, requester_id,
		                      form_values_json, resolved_params_json, form_hash, idempotency_key)
		VALUES ($1, 925000000004, 'dev', 'platform-default', 925000000001, 'alice',
		        '{"instance_type":"ecs.large","password":"plain-secret"}'::jsonb,
		        '{"component":"scrub",
		          "form_values":{"instance_type":"ecs.large","password":"plain-secret"},
		          "defaults":{"instance_type":"ecs.large","password":"plain-secret"},
		          "governance":{"owner":"platform","password":"plain-secret"}}'::jsonb,
		        'hash', 'idem-925')`, requestID)
	require.NoError(t, err)

	up := migrationUp(t, "025_scrub_request_secrets.sql")
	tag, err := pool.Exec(ctx, up)
	require.NoError(t, err)
	assert.Equal(t, int64(1), tag.RowsAffected(), "exactly the request holding plaintext")

	var formValues, resolved []byte
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT form_values_json, resolved_params_json FROM requests WHERE id = $1`, requestID).
		Scan(&formValues, &resolved))

	assert.JSONEq(t, `{"instance_type":"ecs.large","password":"<scrubbed>"}`, string(formValues),
		"the sensitive value is replaced, the ordinary one is kept")
	assert.JSONEq(t, `{"component":"scrub",
		"form_values":{"instance_type":"ecs.large","password":"<scrubbed>"},
		"defaults":{"instance_type":"ecs.large","password":"<scrubbed>"},
		"governance":{"owner":"platform","password":"<scrubbed>"}}`, string(resolved),
		"each scrubbed sub-object loses the sensitive value only; other keys survive verbatim")

	tag, err = pool.Exec(ctx, up)
	require.NoError(t, err)
	assert.Equal(t, int64(0), tag.RowsAffected(), "re-running the migration touches nothing")
}
