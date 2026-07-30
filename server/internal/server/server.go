// Package server assembles the HTTP + Connect-RPC transport into a single
// http.Server. The root http.ServeMux routes:
//
//	/api/...  → Connect handlers (if enabled)
//	/         → gin engine (healthz, ready, metrics, webhooks)
//
// One process, one port, one http.Server.
//
// Cross-cutting concerns (middleware, interceptors) are injected via Options
// (functional options pattern), composable and overridable at startup.
package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/wire"
	"github.com/uptrace/opentelemetry-go-extra/otelzap"
	"go.uber.org/zap"

	"github.com/xuanwu-labs/selfservice-iac/server/internal/config"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/middleware"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/otel"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/web"
)

// Server is the assembled HTTP server — gin + Connect on one port.
type Server struct {
	httpServer *http.Server
	logger     *otelzap.Logger
}

// NewServer assembles the root http.ServeMux from gin engine + Connect handlers,
// applying all Options (middleware, interceptors, handler registration).
//
// When cfg.Connect.Enabled is false, Connect routes are not mounted.
func NewServer(cfg *config.Config, ginEngine *gin.Engine, mwCfg *middleware.ServerConfig, logger *otelzap.Logger) *Server {
	mux := http.NewServeMux()

	// Mount Connect-RPC handlers (if enabled).
	// Connect paths look like: /aether.platform.v1.catalog.CatalogService/ListItems
	// ServeMux longest-prefix matching ensures these match before the "/" catch-all.
	if cfg.Connect.Enabled {
		for _, h := range mwCfg.ConnectHandlers {
			mux.Handle(h.Path, h.Handler)
		}
	}
	// Gin handles operational endpoints (healthz, ready, metrics).
	mux.Handle("/healthz", ginEngine)
	mux.Handle("/ready", ginEngine)
	mux.Handle("/metrics", ginEngine)

	// NOTE: /admin/* is NO LONGER served by gin. Admin operations now flow
	// through the AdminService Connect-RPC handler (registered above as part
	// of mwCfg.ConnectHandlers), which applies the full interceptor chain
	// (Auth + RBAC + Audit + RateLimit). The old gin REST endpoints in
	// api/http/admin.go have been removed (see spec/22-管理后端配置.md).

	// Embedded frontend SPA (go:embed from server/internal/web/dist/).
	// Serves React app with SPA fallback for client-side routing.
	// Registered last so ServeMux longest-prefix matching prefers Connect + Gin routes.
	mux.Handle("/", web.Handler())

	return &Server{
		httpServer: &http.Server{
			Addr:    cfg.Server.Addr,
			Handler: mux,
		},
		logger: logger,
	}
}

// Run starts the HTTP server (blocking).
func (s *Server) Run() error {
	s.logger.Info("server listening", zap.String("addr", s.httpServer.Addr))
	return s.httpServer.ListenAndServe()
}

// Shutdown gracefully stops the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("shutting down http server...")
	err := s.httpServer.Shutdown(ctx)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	s.logger.Info("http server stopped")
	return nil
}

// ProvideMetricsHandler exposes the OTel Prometheus handler for /metrics.
func ProvideMetricsHandler() http.Handler {
	return otel.MetricsHandler()
}

// ProviderSet aggregates the server-layer providers for wire.
var ProviderSet = wire.NewSet(
	NewHTTPServer,
	ProvideServerConfig,
	NewServer,
	ProvideMetricsHandler,
)
