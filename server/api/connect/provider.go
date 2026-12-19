// Package connect provides Connect-RPC handlers for Aether's business APIs.
// provider.go aggregates the wire ProviderSet for all Connect handlers.
//
// As new services land (RequestService, ApprovalService, ...), add their
// constructors here so wire picks them up without touching cmd/server/wire.go.
// The exception is a handler whose collaborators are attached by setters
// after construction (LifecycleHandler below): it is built by a provider at
// the composition root instead.
package connect

import "github.com/google/wire"

// ProviderSet aggregates all Connect-RPC handler providers.
// W1-03: CatalogHandler (List/Get) + CatalogAdminHandler (Publish — the
// Update/Deprecate RPCs were removed) + RegistryHandler (RegisterModule).
// W3-01: LifecycleHandler (request/approval full lifecycle) — constructed by
// provideLifecycleHandler in cmd/server/wire.go, because its W17 destroy
// collaborators and D51 secret box are attached via setters that must survive
// wire generation (provider_test.go documents this exception).
// W5: AdminHandler (admin settings) + EntitlementHandler (D23 entitlements).
var ProviderSet = wire.NewSet(
	NewCatalogHandler,
	NewCatalogAdminHandler,
	NewRegistryHandler,
	NewAdminHandler,
	NewEntitlementHandler,
)
