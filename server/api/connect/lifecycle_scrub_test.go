// lifecycle_scrub_test.go: pins the client-message scrubbing contract —
// errors returned to the client (surface as UI toasts) must pass through the
// same path scrubber the timeline events use, while server logs keep the raw
// text for operators.
package connect

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	pkgerrors "github.com/xuanwu-labs/selfservice-iac/server/internal/errors"
)

// TestScrubPathsShared pins the shared scrubber seam (implementation lives in
// internal/errors; its full contract table is tested there): a Windows path
// loses its host directory prefix and keeps the basename; text without paths
// passes through unchanged.
func TestScrubPathsShared(t *testing.T) {
	t.Run("absolute path collapses to basename", func(t *testing.T) {
		out := pkgerrors.ScrubPaths(`plan failed: exec in C:\work\x\y\terraform.exe: exit 1`)
		assert.NotContains(t, out, `C:\work`, "host filesystem layout must be scrubbed")
		assert.Contains(t, out, "terraform.exe", "basename must survive for diagnosis")
	})

	t.Run("plain message is unchanged", func(t *testing.T) {
		const in = "state lock timeout after 30s"
		assert.Equal(t, in, pkgerrors.ScrubPaths(in))
	})
}

// TestClientMessage pins the handler-side seam: clientMessage formats like
// fmt.Sprintf and scrubs the result, so "pipeline execute: %v" style copy can
// never leak E:\... paths into a client toast.
func TestClientMessage(t *testing.T) {
	t.Run("path-bearing error is scrubbed", func(t *testing.T) {
		msg := clientMessage("pipeline execute: %v", fmt.Errorf(`run plan: chdir C:\work\wt\stack: no such file`))
		assert.Contains(t, msg, "pipeline execute:")
		assert.NotContains(t, msg, `C:\work`)
	})

	t.Run("plain error passes through verbatim", func(t *testing.T) {
		msg := clientMessage("terraform destroy failed: %v | tail: %s", fmt.Errorf("boom"), "Error: VPC not found")
		assert.Equal(t, "terraform destroy failed: boom | tail: Error: VPC not found", msg)
	})
}
