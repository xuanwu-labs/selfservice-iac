// Package connect provides Connect-RPC handlers for Aether's business APIs.
// provider.go aggregates the wire ProviderSet for all Connect handlers.
//
// As new services land (RequestService, ApprovalService, ...), add their
// constructors here so wire picks them up without touching cmd/server/wire.go.
package connect

import "github.com/google/wire"

// ProviderSet aggregates all Connect-RPC handler providers.
// W1-03: CatalogHandler (List/Get) + CatalogAdminHandler (Publish — the
// Update/Deprecate RPCs were removed) + RegistryHandler (RegisterModule).
// W3-01: LifecycleHandler (request/approval full lifecycle).
// W5: AdminHandler (admin settings) + EntitlementHandler (D23 entitlements).
var ProviderSet = wire.NewSet(
	NewCatalogHandler,
	NewCatalogAdminHandler,
	NewRegistryHandler,
	NewLifecycleHandler,
	NewAdminHandler,
	NewEntitlementHandler,
)
