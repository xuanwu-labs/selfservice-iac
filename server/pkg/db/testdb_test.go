package db

// testdb_test.go pins the lifecycle of the shared PG container. Nothing can
// run at the exit of a test binary that has no TestMain, and ryuk is disabled
// on the remote Docker host, so the container used to outlive every package
// run: one full suite left 42 running containers behind.
//
// Requires Docker (DOCKER_HOST). Skipped in -short mode.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartContainer_SelfTerminatesAndIsReplaced(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping DB-dependent test in -short mode (needs Docker via DOCKER_HOST)")
	}
	ctx := context.Background()

	_, _ = startContainer(t)
	require.NotNil(t, pgContainer)
	first := pgContainer
	info, err := first.Inspect(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"timeout"}, info.Config.Entrypoint,
		"the container must run under a timeout so it cannot outlive its test run")
	assert.Equal(t, []string{sharedContainerTTL, "docker-entrypoint.sh", "postgres"}, info.Config.Cmd)
	assert.True(t, info.HostConfig.AutoRemove, "a stopped container must remove itself")

	// A container that has stopped (its timeout ran out) is not reused.
	require.NoError(t, first.Stop(ctx, nil))
	_, _ = startContainer(t)
	assert.NotSame(t, first, pgContainer, "a stopped shared container must be replaced")
	assert.True(t, pgContainer.IsRunning())
}
