package repo_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	testdb "github.com/xuanwu-labs/selfservice-iac/server/pkg/db"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

func modArgs(name string, ownerTeamID int64) (generated.CreateModuleParams, generated.CreateModuleVersionParams) {
	return generated.CreateModuleParams{
			OwnerTeamID: ownerTeamID,
			ID:          utils.GenerateID(), Name: name, GitSource: "http://git.example.com/" + name + ".git",
			ModulePath: "atomic/" + name, Status: "validated",
		},
		generated.CreateModuleVersionParams{
			ID: utils.GenerateID(), Version: "v1.0.0", CommitSha: "aaaa0000",
			VariablesContractJson: []byte(`{"variables":[],"outputs":[]}`),
			RequiredProvidersJson: []byte(`{}`), IsCurrent: true,
		}
}

// TestModuleRepo_RegisterOrBumpVersion_NewModule: first registration creates
// module + current version.
func TestModuleRepo_RegisterOrBumpVersion_NewModule(t *testing.T) {
	if testing.Short() {
		t.Skip("DB test")
	}
	require.NoError(t, utils.Init(0, 0))
	pool := testdb.New(t)
	r := repo.NewModuleRepo(pool)
	ctx := t.Context()

	team := seedOwnerTeam(t, pool) // modules.owner_team_id needs a row to point at
	modArg, verArg := modArgs("bump-new-"+envSuffix(t), team.ID)
	mod, ver, err := r.RegisterOrBumpVersion(ctx, modArg, verArg)
	require.NoError(t, err)
	assert.Equal(t, modArg.Name, mod.Name)
	assert.Equal(t, "v1.0.0", ver.Version)
	assert.True(t, ver.IsCurrent)
}

// TestModuleRepo_RegisterOrBumpVersion_Bump: re-registering the same
// (name, git_source) with a NEW version bumps the version and switches
// is_current — the registry semantic (W24).
func TestModuleRepo_RegisterOrBumpVersion_Bump(t *testing.T) {
	if testing.Short() {
		t.Skip("DB test")
	}
	require.NoError(t, utils.Init(0, 0))
	pool := testdb.New(t)
	r := repo.NewModuleRepo(pool)
	ctx := t.Context()

	team := seedOwnerTeam(t, pool) // modules.owner_team_id needs a row to point at
	modArg, verArg := modArgs("bump-same-"+envSuffix(t), team.ID)
	mod1, _, err := r.RegisterOrBumpVersion(ctx, modArg, verArg)
	require.NoError(t, err)

	verArg2 := verArg
	verArg2.ID = utils.GenerateID()
	verArg2.Version = "v2.0.0"
	verArg2.CommitSha = "bbbb1111"
	mod2, ver2, err := r.RegisterOrBumpVersion(ctx, modArg, verArg2)
	require.NoError(t, err)
	assert.Equal(t, mod1.ID, mod2.ID, "same module row must be reused, not duplicated")
	assert.Equal(t, "v2.0.0", ver2.Version)
	assert.True(t, ver2.IsCurrent)

	// Old version must no longer be current.
	old, err := repo.NewModuleVersionRepo(pool).GetByID(ctx, verArg.ID)
	require.NoError(t, err)
	assert.False(t, old.IsCurrent, "previous current version must be demoted")
}

// TestModuleRepo_RegisterOrBumpVersion_DuplicateVersion: re-registering the
// SAME version returns a friendly sentinel error instead of raw SQL 23505.
func TestModuleRepo_RegisterOrBumpVersion_DuplicateVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("DB test")
	}
	require.NoError(t, utils.Init(0, 0))
	pool := testdb.New(t)
	r := repo.NewModuleRepo(pool)
	ctx := t.Context()

	team := seedOwnerTeam(t, pool) // modules.owner_team_id needs a row to point at
	modArg, verArg := modArgs("bump-dup-"+envSuffix(t), team.ID)
	_, _, err := r.RegisterOrBumpVersion(ctx, modArg, verArg)
	require.NoError(t, err)

	verArg2 := verArg
	verArg2.ID = utils.GenerateID()
	_, _, err = r.RegisterOrBumpVersion(ctx, modArg, verArg2)
	require.Error(t, err)
	assert.ErrorIs(t, err, repo.ErrModuleVersionAlreadyRegistered)
}

// seedOwnerTeam creates the team the test modules belong to, in the same
// database as those modules: modules.owner_team_id is a foreign key.
func seedOwnerTeam(t *testing.T, pool *pgxpool.Pool) *generated.Team {
	t.Helper()
	team, err := generated.New(pool).CreateTeam(t.Context(), generated.CreateTeamParams{
		ID:         utils.GenerateID(),
		Name:       "DBA Team",
		Slug:       "dba",
		Kind:       "dba",
		Status:     "active",
		TagsJson:   []byte(`{}`),
		PolicyJson: []byte(`{}`),
	})
	require.NoError(t, err)
	return &team
}
