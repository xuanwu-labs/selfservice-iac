// lifecycle_duplication_test.go: pins the duplicate-target guard (seam E).
// The stack path is deterministic on (catalog item, env, tenant, team), so a
// second live request for the same target would collide on the same repo dir.
// The pure decision function is tested everywhere; the SQL lookups behind
// hasStack / inflightRequestID carry their own DB-backed tests in data/repo
// (skipped where Docker is unavailable).
package connect

import (
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

// reasonOf extracts the ErrorInfo reason (the business code key, e.g.
// "STATE_CONFLICT") from a connect error, or "" when absent.
func reasonOf(t *testing.T, err error) string {
	t.Helper()
	var cerr *connect.Error
	require.True(t, errors.As(err, &cerr), "error must be a *connect.Error, got %T", err)
	for _, d := range cerr.Details() {
		msg, derr := d.Value()
		if derr != nil {
			continue
		}
		if info, ok := msg.(*errdetails.ErrorInfo); ok {
			return info.Reason
		}
	}
	return ""
}

func TestDuplicateTargetError(t *testing.T) {
	t.Run("clean target passes", func(t *testing.T) {
		assert.NoError(t, duplicateTargetError(false, ""))
	})

	t.Run("existing stack is a state conflict pointing at the inventory", func(t *testing.T) {
		err := duplicateTargetError(true, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "已存在")
		assert.Contains(t, err.Error(), "资源清单")
		assert.Contains(t, err.Error(), "销毁")
		assert.Equal(t, "STATE_CONFLICT", reasonOf(t, err))
	})

	t.Run("in-flight request is a conflict naming its id", func(t *testing.T) {
		err := duplicateTargetError(false, "123456789")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "123456789")
		assert.Contains(t, err.Error(), "工单")
		assert.Equal(t, "STATE_CONFLICT", reasonOf(t, err))
	})

	t.Run("stack wins when both signals fire", func(t *testing.T) {
		err := duplicateTargetError(true, "123456789")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "已存在")
		assert.NotContains(t, err.Error(), "123456789")
	})
}
