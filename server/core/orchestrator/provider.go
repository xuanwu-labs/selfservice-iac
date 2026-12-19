// Package orchestrator provider.go exposes the wire ProviderSet so the
// assembled app (cmd/server/wire.go) can construct the Pipeline and
// ApprovalService with their injected collaborators.
//
// The concrete adapters (CodeGenerator / TerramateRunner / WorkspaceManager /
// RequestStore / EventLogger / ApprovalDecisionRecorder) are bound elsewhere —
// in their owning packages' ProviderSets or in cmd/server/wire.go — so this
// file only declares the constructors the orchestrator package itself owns.
//
// NewPipeline and NewResolver are NOT registered here: they are constructed by
// composition-root providers (providePipeline / provideResolver in
// cmd/server/wire.go) because the pipeline's SetInventoryCollector and the
// resolver's SetSecretBox side effects must survive wire generation, and the
// generated injector can only express them through those providers.
package orchestrator

import "github.com/google/wire"

// ProviderSet wires the orchestrator's own constructors. Interface bindings
// for the collaborators (RequestStore, CodeGenerator, TerramateRunner,
// WorkspaceManager, EventLogger, ApprovalDecisionRecorder) live in
// cmd/server/wire.go; add wire.Bind entries there as each real implementation
// lands (W1-02 repo, W2-05 codegen, W2-07 workspace, ...).
var ProviderSet = wire.NewSet(
	NewApprovalService,
	NewEventLogger,
)
