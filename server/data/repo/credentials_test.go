package repo_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	testdb "github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
)

// setupCredsRepoTestDB starts a fresh test DB (testcontainers + migrate) and
// returns a CredentialsRepo bound to a freshly-pinned SecretStore. Skipped in
// -short mode (needs Docker via DOCKER_HOST; see TD-002).
func setupCredsRepoTestDB(t *testing.T) *repo.CredentialsRepo {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping DB-dependent test in -short mode (needs Docker via DOCKER_HOST)")
	}
	if err := utils.Init(0, 0); err != nil {
		t.Fatalf("snowflake init: %v", err)
	}
	t.Setenv("AETHER_SECRET_KEY", testPinSecretKey(t))
	store, err := secrets.NewSecretStore(zap.NewNop(), false)
	require.NoError(t, err)
	pool := testdb.New(t)
	return repo.NewCredentialsRepo(pool, store)
}

// testPinSecretKey returns a base64-encoded 32-byte random key, stable for
// the test process.
func testPinSecretKey(t *testing.T) string {
	t.Helper()
	// Reuse the secrets package's own pinned-key helper indirectly: any 32B
	// base64 key works. Use a fixed test key for determinism.
	return "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" // 32 bytes of 0x00, base64
}

func TestCredentialCreateListResolveRoundTrip(t *testing.T) {
	r := setupCredsRepoTestDB(t)

	created, err := r.Create(t.Context(), repo.CreateParams{
		Kind:           repo.CredentialKindGit,
		Name:           "Gitea Platform Token",
		CredentialType: "https_token",
		TargetHost:     "gitea.example.com",
		Username:       "oauth2",
		Secret:         "ghp_super_secret_value_123",
	})
	require.NoError(t, err)
	assert.Equal(t, "git", created.Kind)
	assert.True(t, created.HasSecret, "HasSecret must be true after Create")

	// List: must NOT carry plaintext; HasSecret flag is the only signal.
	listed, err := r.List(t.Context(), repo.CredentialKindGit)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.True(t, listed[0].HasSecret)
	assert.Empty(t, listed[0].Username, "username returned ok (non-secret)") // username is the public id
	assert.Equal(t, "oauth2", listed[0].Username)

	// Resolve: returns plaintext only here. Caller MUST zero after use.
	resolved, err := r.Resolve(t.Context(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, "ghp_super_secret_value_123", resolved.Secret)
	defer secrets.ZeroBytes([]byte(resolved.Secret))
}

func TestCredentialUniqueKindName(t *testing.T) {
	r := setupCredsRepoTestDB(t)
	_, err := r.Create(t.Context(), repo.CreateParams{
		Kind: repo.CredentialKindGit, Name: "dup", CredentialType: "https_token", Secret: "x",
	})
	require.NoError(t, err)
	_, err = r.Create(t.Context(), repo.CreateParams{
		Kind: repo.CredentialKindGit, Name: "dup", CredentialType: "https_token", Secret: "y",
	})
	require.Error(t, err, "expected UNIQUE(kind,name) violation")

	// Same name but different kind is fine.
	_, err = r.Create(t.Context(), repo.CreateParams{
		Kind: repo.CredentialKindState, Name: "dup", CredentialType: "aksk", Secret: "z",
	})
	require.NoError(t, err)
}

func TestCredentialFindByHost(t *testing.T) {
	r := setupCredsRepoTestDB(t)
	_, err := r.Create(t.Context(), repo.CreateParams{
		Kind: repo.CredentialKindGit, Name: "g1", CredentialType: "https_token",
		TargetHost: "git.example.com", Secret: "t1",
	})
	require.NoError(t, err)

	// Match by host.
	got, err := r.FindByHost(t.Context(), repo.CredentialKindGit, "git.example.com")
	require.NoError(t, err)
	assert.Equal(t, "g1", got.Name)

	// No match.
	_, err = r.FindByHost(t.Context(), repo.CredentialKindGit, "other.example.com")
	require.ErrorIs(t, err, repo.ErrCredentialNotFound)
}

func TestCredentialResolveAADPin(t *testing.T) {
	// Encrypt under one key, then re-init the store with a different key:
	// Resolve must fail. This guards against silent key rotation wiping data
	// without detection. Done in-process via two stores over the same DB.
	if testing.Short() {
		t.Skip("short mode")
	}
	if err := utils.Init(0, 0); err != nil {
		t.Fatalf("snowflake init: %v", err)
	}
	t.Setenv("AETHER_SECRET_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	store1, _ := secrets.NewSecretStore(zap.NewNop(), false)
	pool := testdb.New(t)
	r1 := repo.NewCredentialsRepo(pool, store1)
	created, err := r1.Create(t.Context(), repo.CreateParams{
		Kind: repo.CredentialKindGit, Name: "k", CredentialType: "https_token", Secret: "v",
	})
	require.NoError(t, err)

	// New key, same DB row → decrypt fails.
	t.Setenv("AETHER_SECRET_KEY", "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=")
	store2, _ := secrets.NewSecretStore(zap.NewNop(), false)
	r2 := repo.NewCredentialsRepo(pool, store2)
	_, err = r2.Resolve(t.Context(), created.ID)
	require.Error(t, err, "Resolve must fail under wrong key")
}

func TestCredentialDeleteAndReferenceCount(t *testing.T) {
	r := setupCredsRepoTestDB(t)
	created, err := r.Create(t.Context(), repo.CreateParams{
		Kind: repo.CredentialKindGit, Name: "tok", CredentialType: "https_token", Secret: "s",
	})
	require.NoError(t, err)

	// No references yet.
	n, err := r.CountReferences(t.Context(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, n)

	// Delete succeeds.
	require.NoError(t, r.Delete(t.Context(), created.ID))
	_, err = r.Get(t.Context(), created.ID)
	require.ErrorIs(t, err, repo.ErrCredentialNotFound)
}
