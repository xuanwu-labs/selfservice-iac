package errors

import (
	"context"
	stderrors "errors"
	"log"

	"connectrpc.com/connect"

	commonv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/common"
)

// WrapInterceptor returns a Connect interceptor that catches raw Go errors
// (not already a *connect.Error) and wraps them as a structured INTERNAL_ERROR.
// This is the safety net: if a handler forgets to use errors.New and returns a
// bare error, clients never see an unstructured 500 with a leaked internal
// message — they get a typed INTERNAL_ERROR.
//
// Errors already structured via errors.New (IsConnectError == true) pass
// through with their original code/details preserved.
//
// Task 2.1 close-out: this is the single EXIT for every client-bound error
// message, so it is also where path scrubbing is enforced uniformly — each
// outgoing message goes through ScrubPaths (the same scrubber the timeline
// events use). When scrubbing actually changed the message, the raw text is
// logged once so operators keep the full copy. Handlers that pre-scrub via
// clientMessage (and log the raw error themselves) simply produce messages
// the exit scrubber no longer changes, so they never double-log.
//
// Known limitation: the check is IsConnectError, which is true for ANY
// *connect.Error — including ones a handler built directly via connect.NewError
// without going through this package. Such errors pass through (scrubbed).
// Enforcing "every structured error must come from errors.New" requires a lint
// rule or a custom error type; deferred. Place this AFTER business interceptors.
func WrapInterceptor() connect.Interceptor {
	return &wrapInterceptor{}
}

type wrapInterceptor struct{}

func (i *wrapInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		resp, err := next(ctx, req)
		if err == nil {
			return resp, nil
		}
		return resp, ScrubbedExitError(err)
	}
}

func (i *wrapInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i *wrapInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		err := next(ctx, conn)
		if err == nil {
			return nil
		}
		return ScrubbedExitError(err)
	}
}

// ScrubbedExitError is the last stop before an error message reaches a
// client. Raw (unstructured) errors keep the existing behavior — wrapped as
// a structured INTERNAL_ERROR — while every message, raw or structured, is
// run through ScrubPaths. Structured errors keep their gRPC code, business
// code (ErrorInfo reason) and details; a rebuilt *connect.Error is only
// produced when scrubbing actually changed the message, so untouched errors
// pass through by identity. A message that changed is logged once with its
// original text.
func ScrubbedExitError(err error) error {
	cerr := new(connect.Error)
	if !stderrors.As(err, &cerr) {
		// Raw error — wrap as INTERNAL_ERROR so the client gets a structured
		// error instead of a leaked internal message (existing behavior),
		// scrubbing the message first.
		msg := err.Error()
		scrubbed := ScrubPaths(msg)
		if scrubbed != msg {
			log.Printf("[errors] client-bound error message scrubbed (raw text kept in server log): %s", msg)
		}
		return NewFromError(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal, stderrors.New(scrubbed))
	}

	msg := cerr.Message()
	scrubbed := ScrubPaths(msg)
	if scrubbed == msg {
		// Nothing to scrub — preserve the original error untouched.
		return err
	}
	log.Printf("[errors] client-bound error message scrubbed (raw text kept in server log): %s", msg)
	out := connect.NewError(cerr.Code(), stderrors.New(scrubbed))
	for key, vals := range cerr.Meta() {
		for _, v := range vals {
			out.Meta().Set(key, v)
		}
	}
	for _, d := range cerr.Details() {
		out.AddDetail(d)
	}
	return out
}

// Compile-time check: wrapInterceptor implements connect.Interceptor.
var _ connect.Interceptor = (*wrapInterceptor)(nil)
