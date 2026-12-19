package errors

import (
	"bytes"
	"context"
	stderrors "errors"
	"log"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"

	commonv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/common"
)

// TestScrubPaths pins the path-scrubbing contract (moved here from
// core/orchestrator — it is a transport-boundary concern): Windows path text
// collapses to final segments, non-path text passes through verbatim.
func TestScrubPaths(t *testing.T) {
	tests := []struct {
		name            string
		in              string
		wantContains    []string
		wantNotContains []string
		wantUnchanged   bool
	}{
		{
			name:            "drive paths with spaces collapse to basename",
			in:              `running C:\Program Files\terramate\terraform.exe apply (in /application/ecs-dev): worktree C:\work\tmp\plan.tfplan`,
			wantContains:    []string{"terraform.exe", "plan.tfplan", "/application/ecs-dev"},
			wantNotContains: []string{`C:\Program Files`, `C:\work`, `\terramate`, `\tmp`},
		},
		{
			name:            "trailing-colon path is scrubbed",
			in:              `shared clone req-1 <- E:\repo: exec: "git": not found`,
			wantContains:    []string{"repo exec:", `"git"`, "not found"},
			wantNotContains: []string{`E:\repo`},
		},
		{
			name:            "quoted path scrubs up to the quote",
			in:              `open "C:\work\x\plan.tfplan": no such file`,
			wantContains:    []string{"plan.tfplan"},
			wantNotContains: []string{`C:\work`},
		},
		{
			name:            "drive-less backslash fragment collapses",
			in:              `merge failed at tools\terramate\terraform.exe stage`,
			wantContains:    []string{"terraform.exe"},
			wantNotContains: []string{`\terramate`},
		},
		{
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

// captureStdLog redirects the standard logger into a buffer for the duration
// of f (tests using it must not run in parallel).
func captureStdLog(t *testing.T, f func()) string {
	t.Helper()
	var buf bytes.Buffer
	flags := log.Flags()
	out := log.Writer()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(out)
		log.SetFlags(flags)
	}()
	f()
	return buf.String()
}

// runWrapUnary drives a request through WrapInterceptor with a handler that
// fails with err, and returns the server log plus the client-visible error.
func runWrapUnary(t *testing.T, err error) (string, error) {
	t.Helper()
	unary := WrapInterceptor().WrapUnary(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
		return connect.NewResponse(&commonv1.Actor{}), err
	})
	var clientErr error
	logged := captureStdLog(t, func() {
		_, clientErr = unary(context.Background(), connect.NewRequest(&commonv1.Actor{}))
	})
	require.Error(t, clientErr)
	return logged, clientErr
}

// reasonOf extracts the ErrorInfo reason (business code key) from the
// client-visible error, or "" when absent.
func reasonOf(t *testing.T, err error) string {
	t.Helper()
	cerr := new(connect.Error)
	require.True(t, stderrors.As(err, &cerr), "client error must be *connect.Error, got %T", err)
	for _, d := range cerr.Details() {
		if msg, derr := d.Value(); derr == nil {
			if ei, isInfo := msg.(*errdetails.ErrorInfo); isInfo {
				return ei.Reason
			}
		}
	}
	return ""
}

// TestWrapInterceptorScrubbedExit pins the unified exit-scrubbing contract:
// EVERY client-bound error message passes ScrubPaths at the interceptor,
// business code and gRPC code are preserved, and the raw message is logged
// once exactly when scrubbing changed it.
func TestWrapInterceptorScrubbedExit(t *testing.T) {
	t.Run("structured error keeps code and business reason, message scrubbed", func(t *testing.T) {
		in := New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeFailedPrecondition,
			"stack dir C:\\work\\wt\\stack already exists")
		logged, clientErr := runWrapUnary(t, in)

		cerr := new(connect.Error)
		require.True(t, stderrors.As(clientErr, &cerr))
		assert.Equal(t, connect.CodeFailedPrecondition, cerr.Code(), "gRPC code must be preserved")
		assert.Equal(t, "STATE_CONFLICT", reasonOf(t, clientErr), "business code must be preserved")
		assert.NotContains(t, cerr.Message(), `C:\work`)
		assert.Contains(t, cerr.Message(), "stack", "message context survives")
		assert.Contains(t, logged, `C:\work\wt\stack`, "raw message must be logged once")
	})

	t.Run("raw error wraps to INTERNAL_ERROR with a scrubbed message", func(t *testing.T) {
		in := stderrors.New(`exec: chdir C:\work\wt\req-1\stack: no such file`)
		logged, clientErr := runWrapUnary(t, in)

		cerr := new(connect.Error)
		require.True(t, stderrors.As(clientErr, &cerr))
		assert.Equal(t, connect.CodeInternal, cerr.Code())
		assert.Equal(t, "INTERNAL_ERROR", reasonOf(t, clientErr))
		assert.NotContains(t, cerr.Message(), `C:\work`)
		assert.Contains(t, logged, `C:\work\wt\req-1\stack`)
	})

	t.Run("plain message passes through untouched and is NOT logged", func(t *testing.T) {
		in := New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeFailedPrecondition,
			"version mismatch: client=3 server=5")
		logged, clientErr := runWrapUnary(t, in)

		cerr := new(connect.Error)
		require.True(t, stderrors.As(clientErr, &cerr))
		assert.Equal(t, "version mismatch: client=3 server=5", cerr.Message())
		assert.Equal(t, connect.CodeFailedPrecondition, cerr.Code())
		assert.Equal(t, "STATE_CONFLICT", reasonOf(t, clientErr))
		assert.Empty(t, logged, "unchanged messages must not produce scrub logs")
	})

	t.Run("trailing-colon git path is scrubbed at the exit", func(t *testing.T) {
		in := New(commonv1.ErrorCode_ERROR_CODE_GIT_OPERATION_FAILED, connect.CodeInternal,
			`shared clone req-1 <- E:\repo: exec: "git": not found`)
		logged, clientErr := runWrapUnary(t, in)

		cerr := new(connect.Error)
		require.True(t, stderrors.As(clientErr, &cerr))
		assert.NotContains(t, cerr.Message(), `E:\repo`)
		assert.Contains(t, logged, `E:\repo`)
	})
}
