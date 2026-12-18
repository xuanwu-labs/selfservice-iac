package connect

// Handler-level tests for registry parameter/validation error mapping
// (defect: parameter errors used to be reported as ERROR_CODE_INTERNAL_ERROR).
// These paths all return before the service or database is touched, so they
// run in-memory; only AddModuleDependencies needs a non-nil pool, satisfied
// by a pool pointed at an unreachable port (no Docker required — the parse
// error fires before any query).

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	platformerrors "github.com/xuanwu-labs/selfservice-iac/server/internal/errors"
	registryv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/registry"
)

// assertSchemaInvalid checks the structured error carries the business reason
// and transport code expected for parameter/validation failures.
func assertSchemaInvalid(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	reason, ok := platformerrors.CodeOf(err)
	require.True(t, ok, "must be a structured platform error with an ErrorInfo reason")
	assert.Equal(t, "SCHEMA_INVALID", reason,
		"parameter/validation failures must use SCHEMA_INVALID, not INTERNAL_ERROR")
	code, ok := platformerrors.GRPCCodeOf(err)
	require.True(t, ok)
	assert.Equal(t, connect.CodeInvalidArgument, code)
}

func TestRegistryHandler_RegisterModule_ParamErrorsAreSchemaInvalid(t *testing.T) {
	h := NewRegistryHandler(nil, nil) // svc untouched: parse errors return first

	t.Run("non-numeric owner_team_id", func(t *testing.T) {
		req := connect.NewRequest(&registryv1.RegisterModuleRequest{OwnerTeamId: "abc"})
		_, err := h.RegisterModule(context.Background(), req)
		assertSchemaInvalid(t, err)
	})

	t.Run("non-numeric x-git-credential-id header", func(t *testing.T) {
		req := connect.NewRequest(&registryv1.RegisterModuleRequest{OwnerTeamId: "123"})
		req.Header().Set("x-git-credential-id", "xyz")
		_, err := h.RegisterModule(context.Background(), req)
		assertSchemaInvalid(t, err)
	})
}

func TestRegistryHandler_ListGitRefs_ParamErrorsAreSchemaInvalid(t *testing.T) {
	h := NewRegistryHandler(nil, nil) // svc untouched: these paths return first

	t.Run("empty git_source", func(t *testing.T) {
		req := connect.NewRequest(&registryv1.ListGitRefsRequest{})
		_, err := h.ListGitRefs(context.Background(), req)
		assertSchemaInvalid(t, err)
	})

	t.Run("non-numeric credential_id", func(t *testing.T) {
		req := connect.NewRequest(&registryv1.ListGitRefsRequest{GitSource: "git@example.com:x.git", CredentialId: "notanumber"})
		_, err := h.ListGitRefs(context.Background(), req)
		assertSchemaInvalid(t, err)
	})
}

// unreachablePool builds a non-nil pool whose first query fails fast (loopback
// port 1 refuses instantly) — enough to get past the nil-pool guard without
// any database.
func unreachablePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, "postgres://u:p@127.0.0.1:1/nope")
	require.NoError(t, err, "pool construction must not dial")
	t.Cleanup(pool.Close)
	return pool
}

func TestRegistryHandler_AddModuleDependencies_ParamErrorsAreSchemaInvalid(t *testing.T) {
	h := NewRegistryHandler(nil, unreachablePool(t))

	t.Run("non-numeric module_version_id", func(t *testing.T) {
		req := connect.NewRequest(&registryv1.AddModuleDependenciesRequest{ModuleVersionId: "abc"})
		_, err := h.AddModuleDependencies(context.Background(), req)
		assertSchemaInvalid(t, err)
	})
}

// The spec's error semantics apply to every registry parameter, not only to
// RegisterModule / ListGitRefs: an unparseable module id is a caller mistake
// on GetModule and DeprecateModule too.
func TestRegistryHandler_ModuleLookups_ParamErrorsAreSchemaInvalid(t *testing.T) {
	h := NewRegistryHandler(nil, unreachablePool(t))

	t.Run("GetModule non-numeric module_id", func(t *testing.T) {
		req := connect.NewRequest(&registryv1.GetModuleRequest{ModuleId: "abc"})
		_, err := h.GetModule(context.Background(), req)
		assertSchemaInvalid(t, err)
	})

	t.Run("DeprecateModule non-numeric module_id", func(t *testing.T) {
		req := connect.NewRequest(&registryv1.DeprecateModuleRequest{ModuleId: "abc"})
		_, err := h.DeprecateModule(context.Background(), req)
		assertSchemaInvalid(t, err)
	})
}
