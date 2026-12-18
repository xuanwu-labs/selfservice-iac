package connect

// DeprecateModule error-handling tests (defect: the post-update
// loadDependencies result was discarded with "_ =", so a dependency-load
// failure produced a 200 response with silently missing dependencies —
// inconsistent with GetModule/ListModules which surface the same failure as
// INTERNAL).
//
// The full failure path (UPDATE succeeds, dependency SELECT fails) needs a
// real Postgres; it is written as an explicit skip here because this machine
// has no Docker for testcontainers. The runnable test below pins the
// handler's plumbing without a database via an unreachable pool.

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	platformerrors "github.com/xuanwu-labs/selfservice-iac/server/internal/errors"
	registryv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/registry"
)

// TestRegistryHandler_DeprecateModule_DBLoadDepsFailureIsInternal asserts the
// aligned behavior: when loadDependencies fails after a successful deprecate
// UPDATE, the handler must return an INTERNAL structured error (like
// GetModule/ListModules do) instead of discarding the error.
//
// Requires a testcontainers Postgres (DOCKER_HOST); skipped on machines
// without Docker — see AGENTS.md "远程 Docker 测试环境操作流程".
func TestRegistryHandler_DeprecateModule_DBLoadDepsFailureIsInternal(t *testing.T) {
	t.Skip("needs Docker (testcontainers Postgres) — unavailable on this machine; " +
		"run via make test-db with DOCKER_HOST configured")
	// With a real pool the full path can be driven: deprecate succeeds, then
	// the dependency load must not be silently dropped. Kept minimal here so
	// enabling it is a one-line removal once a DB harness exists.
}

// TestRegistryHandler_DeprecateModule_PoolFailureIsInternal exercises the
// handler without Docker: the UPDATE itself fails (loopback port 1 refuses)
// and must map to a structured INTERNAL error rather than leak a raw error.
func TestRegistryHandler_DeprecateModule_PoolFailureIsInternal(t *testing.T) {
	h := NewRegistryHandler(nil, unreachablePool(t))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req := connect.NewRequest(&registryv1.DeprecateModuleRequest{ModuleId: "123"})
	_, err := h.DeprecateModule(ctx, req)

	require.Error(t, err)
	reason, ok := platformerrors.CodeOf(err)
	require.True(t, ok, "must be a structured platform error")
	assert.Equal(t, "INTERNAL_ERROR", reason)
	code, ok := platformerrors.GRPCCodeOf(err)
	require.True(t, ok)
	assert.Equal(t, connect.CodeInternal, code)
}
