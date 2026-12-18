package orchestrator

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestScrubPaths pins the ScrubPaths contract in table form: Windows path
// text collapses to final segments (stack context survives, host filesystem
// layout does not), while non-path text passes through verbatim.
func TestScrubPaths(t *testing.T) {
	tests := []struct {
		name            string
		in              string
		wantContains    []string
		wantNotContains []string
		wantUnchanged   bool
	}{
		{
			// W30 regression input: a drive path with spaces mid-path AND a
			// second path later in the same line. Both must collapse to their
			// basenames.
			name:            "drive paths with spaces collapse to basename",
			in:              `running D:\develop tools\terramate\terraform.exe apply (in /application/ecs-dev): worktree E:\Iac\tmp\plan.tfplan`,
			wantContains:    []string{"terraform.exe", "plan.tfplan", "/application/ecs-dev"},
			wantNotContains: []string{`D:\develop`, `E:\Iac`, `\terramate`, `\tmp`},
		},
		{
			// Agent-found R3: git error text formats paths with a trailing
			// colon ("E:\repo: exec: ...") — a bare LastIndexAny used to
			// return those unchanged. The trailing colon is part of the path
			// token and goes with it; the surrounding cause text survives.
			name:            "trailing-colon path is scrubbed",
			in:              `shared clone req-1 <- E:\repo: exec: "git": not found`,
			wantContains:    []string{"repo exec:", `"git"`, "not found"},
			wantNotContains: []string{`E:\repo`},
		},
		{
			// Boundary: the path regex stops at the closing quote, so quoted
			// paths still scrub fully.
			name:            "quoted path scrubs up to the quote",
			in:              `open "E:\Iac\x\plan.tfplan": no such file`,
			wantContains:    []string{"plan.tfplan"},
			wantNotContains: []string{`E:\Iac`},
		},
		{
			// Boundary: fragments without a drive letter (leftovers of an
			// already-partially-scrubbed line) still collapse.
			name:            "drive-less backslash fragment collapses",
			in:              `merge failed at tools\terramate\terraform.exe stage`,
			wantContains:    []string{"terraform.exe"},
			wantNotContains: []string{`\terramate`},
		},
		{
			// Boundary: only Windows layout is host-identifying; POSIX paths
			// are repo-relative context and stay as-is.
			name:          "posix path is left alone",
			in:            `plan written to /application/ecs-dev/plan.tfplan`,
			wantUnchanged: true,
		},
		{
			name:          "plain message is unchanged",
			in:            "state lock timeout after 30s",
			wantUnchanged: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := ScrubPaths(tc.in)
			if tc.wantUnchanged {
				assert.Equal(t, tc.in, out)
				return
			}
			for _, want := range tc.wantContains {
				assert.Contains(t, out, want)
			}
			for _, ban := range tc.wantNotContains {
				assert.NotContains(t, out, ban)
			}
		})
	}
}
