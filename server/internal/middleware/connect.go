// Package middleware: connect.go — Connect-RPC interceptors.
//
// Each interceptor is a pure function returning connect.UnaryInterceptorFunc.
// The server layer composes them via Options at startup. Phase 1: pass-through
// skeletons; real enforcement logic lands with the auth/identity modules.
package middleware

import (
	"context"

	"connectrpc.com/connect"
	"github.com/uptrace/opentelemetry-go-extra/otelzap"
	"go.uber.org/zap"

	"github.com/xuanwu-labs/selfservice-iac/server/internal/auth"
)

// Auth returns a Connect interceptor that validates credentials.
// MVP: reads X-Aether-User header (simple identity for dev without OIDC).
// Phase 2: replace with real OIDC/JWT verification (doc 05).
func ConnectAuth() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			// MVP identity: read X-Aether-User header set by the frontend.
			// When present, inject into ctx so handlers can use SubjectFromContext.
			if user := req.Header().Get("X-Aether-User"); user != "" {
				ctx = auth.WithSubject(ctx, user)
			}
			return next(ctx, req)
		}
	}
}

// RBAC returns a Connect interceptor that enforces role-based access control.
// MVP: pass-through (all authenticated users can do everything except
// self-approve, which is checked in DecideApproval). Phase 2: real RBAC
// via EvaluateRBAC against role_bindings.
func ConnectRBAC() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			return next(ctx, req)
		}
	}
}

// Audit returns a Connect interceptor that records each RPC for the audit trail.
// Uses otelzap so the log line carries the active trace_id (D41/D28).
func ConnectAudit(logger *otelzap.Logger) connect.UnaryInterceptorFunc {
	if logger == nil {
		logger = otelzap.New(zap.NewNop())
	}
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			proc := req.Spec().Procedure
			resp, err := next(ctx, req)
			logger.Ctx(ctx).Info("rpc",
				zap.String("procedure", proc),
				zap.Error(err),
			)
			return resp, err
		}
	}
}

// ConnectRateLimit returns a Connect interceptor for per-actor rate limiting.
// Phase 1: pass-through.
func ConnectRateLimit() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			// TODO: per-actor token bucket.
			return next(ctx, req)
		}
	}
}
