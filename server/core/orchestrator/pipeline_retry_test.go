package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPipeline_Retry pins the W25 #12 retry contract (seam B): Retry moves a
// failed_retryable request back to generating (codegen is idempotent, so the
// subsequent Execute re-drives from the top), and REFUSES every other status
// — before the fix the retry button was a silent no-op because Execute's
// default branch ignores reserved states.
func TestPipeline_Retry(t *testing.T) {
	t.Run("failed_retryable retries into generating", func(t *testing.T) {
		p, _, _, _, store, rec := newTestPipeline(StatusFailedRetryable)

		require.NoError(t, p.Retry(context.Background(), 1, "web-retry"))

		assert.Equal(t, StatusGenerating, store.req.Status)
		last := rec.Last()
		require.NotNil(t, last, "retry must log exactly one transition event")
		var from string
		if last.FromStatus != nil {
			from = *last.FromStatus
		}
		assert.Equal(t, StatusFailedRetryable, from)
		assert.Equal(t, StatusGenerating, *last.ToStatus)
	})

	t.Run("retry then Execute re-drives to the approval wait point", func(t *testing.T) {
		p, _, _, _, store, _ := newTestPipeline(StatusFailedRetryable)

		require.NoError(t, p.Retry(context.Background(), 1, "web-retry"))
		require.NoError(t, p.Execute(context.Background(), 1))

		assert.Equal(t, StatusPendingApproval, store.req.Status)
	})

	for _, status := range []string{
		StatusSucceeded, StatusFailedTerminal, StatusCancelled, StatusRejected,
		StatusApplying, StatusPlanning, StatusPendingApproval, StatusGenerating,
	} {
		t.Run("rejects "+status, func(t *testing.T) {
			p, _, _, _, store, rec := newTestPipeline(status)

			err := p.Retry(context.Background(), 1, "web-retry")

			require.Error(t, err)
			assert.Contains(t, err.Error(), "retry only valid for failed_retryable")
			assert.Equal(t, status, store.req.Status, "status must not change")
			assert.Equal(t, 0, rec.Count(), "no event may be logged for a rejected retry")
		})
	}
}
