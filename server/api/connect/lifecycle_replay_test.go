// lifecycle_replay_test.go: pins the W29 C6 idempotent-replay contract at the
// pure shouldReplayRequest seam (the DB lookup stays in the handler; this
// table owns the decision).
package connect

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestShouldReplayRequest(t *testing.T) {
	cases := []struct {
		name        string
		status      string
		stackExists bool
		want        bool
	}{
		// In-flight requests always replay (double-submit protection) —
		// stack existence is irrelevant for them.
		{"in-flight replays", "generating", false, true},
		{"in-flight replays even with live stack", "planning", true, true},
		{"retryable failure counts as in-flight", "failed_retryable", false, true},
		{"expired is not terminal and replays", "expired", false, true},

		// Terminal + live stack: replay returns the existing request.
		{"succeeded with live stack replays", "succeeded", true, true},
		{"failed_terminal with live stack replays", "failed_terminal", true, true},
		{"cancelled with live stack replays", "cancelled", true, true},
		{"rejected with live stack replays", "rejected", true, true},

		// Terminal + destroyed stack: the user is legitimately rebuilding —
		// the old request must NOT replay (it used to silently block).
		{"succeeded with destroyed stack allows rebuild", "succeeded", false, false},
		{"failed_terminal with destroyed stack allows rebuild", "failed_terminal", false, false},
		{"cancelled with destroyed stack allows rebuild", "cancelled", false, false},
		{"rejected with destroyed stack allows rebuild", "rejected", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, shouldReplayRequest(tc.status, tc.stackExists))
		})
	}
}
