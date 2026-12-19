//go:build wireinject

// Package main is the Aether platform server entry point.
// wire.go is the composition root for wire DI. Plain constructor calls live
// in each layer's ProviderSet; everything wire cannot express by type alone
// lives here as a named provider:
//
//   - config-sourced strings (worktree root, node id, binary paths) that wire
//     could not tell apart, read from *config.Config and passed to the
//     untouched domain constructors;
//   - setter-based collaborators (destroy path, inventory collector, secret
//     boxes) so the generated injector keeps those wires;
//   - the event bus with the audit logger registered on it, kept alive as an
//     App field;
//   - interface bindings where one concrete type satisfies several consumer
//     interfaces (documented per bind below).
//
// All transport assembly lives in internal/server/.
package main

import (
	"context"

	"github.com/google/wire"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/uptrace/opentelemetry-go-extra/otelzap"
	"go.uber.org/zap"

	"github.com/xuanwu-labs/selfservice-iac/server/api"
	connectapi "github.com/xuanwu-labs/selfservice-iac/server/api/connect"
	"github.com/xuanwu-labs/selfservice-iac/server/core"
	"github.com/xuanwu-labs/selfservice-iac/server/core/audit"
	"github.com/xuanwu-labs/selfservice-iac/server/core/codegen"
	"github.com/xuanwu-labs/selfservice-iac/server/core/events"
	"github.com/xuanwu-labs/selfservice-iac/server/core/orchestrator"
	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
	"github.com/xuanwu-labs/selfservice-iac/server/core/terramate"
	"github.com/xuanwu-labs/selfservice-iac/server/core/workspace"
	"github.com/xuanwu-labs/selfservice-iac/server/data"
	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/config"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/server"
)

// App is the assembled platform server — the output of wire.
//
// EventBus is an App field (not a local) because Phase 1 has no other
// consumer for the bus: the audit handler registration inside provideEventBus
// is the wiring that must survive generation, and wire only constructs what
// the injector output reaches.
type App struct {
	Config   *config.Config
	Logger   *otelzap.Logger
	Server   *server.Server
	EventBus *events.EventBus
}

// --- Wire providers ---

// provideLogger returns a trace-aware otelzap logger. OTel SDK is initialized
// in main.go BEFORE wire runs, so the global TracerProvider is ready when this
// executes — the returned logger carries trace_id in every Ctx() log call (D41).
func provideLogger(cfg *config.Config) *otelzap.Logger {
	var base *zap.Logger
	if cfg.LogLevel == "debug" {
		base, _ = zap.NewDevelopment()
	} else {
		base, _ = zap.NewProduction()
	}
	return otelzap.New(base)
}

// provideBaseLogger returns the plain zap logger shared by the event bus and
// the secret store (same selection rules as provideLogger, separate instance —
// those components log plaintext-free operational lines, not traces).
func provideBaseLogger(cfg *config.Config) *zap.Logger {
	baseLogger, _ := zap.NewProduction()
	if cfg.LogLevel == "debug" {
		baseLogger, _ = zap.NewDevelopment()
	}
	return baseLogger
}

// provideAppContext supplies the background context used by data-layer
// providers (e.g. pgxpool construction).
func provideAppContext() context.Context { return context.Background() }

// provideEventBus constructs the in-process event bus and registers the audit
// logger as a handler so published events become audit rows (D5). Other
// handlers can be registered here as they land.
func provideEventBus(baseLogger *zap.Logger, auditLogger *audit.AuditLogger) *events.EventBus {
	eventBus := events.NewEventBus(baseLogger)
	eventBus.Register(auditLogger.AsEventHandler())
	return eventBus
}

// provideWorkspaceManager reads the two config-sourced strings the Manager
// needs. wire cannot distinguish same-typed parameters, so the composition
// root resolves them from config and NewManager keeps its test-friendly
// signature.
func provideWorkspaceManager(cfg *config.Config, pool *pgxpool.Pool) *workspace.Manager {
	return workspace.NewManager(cfg.Workspace.WorktreeRoot, cfg.Workspace.NodeID, pool)
}

// provideLifecycleRepo reads the config-sourced worktree root the repo needs
// for stack-dir paths (same value workspace.NewManager receives).
func provideLifecycleRepo(pool *pgxpool.Pool, cfg *config.Config) *repo.LifecycleRepo {
	return repo.NewLifecycleRepo(pool, cfg.Workspace.WorktreeRoot)
}

// provideExecAdapter reads the terramate binary path from config (empty =
// "terramate" on PATH).
func provideExecAdapter(cfg *config.Config) *terramate.ExecAdapter {
	return terramate.NewExecAdapter(cfg.Terramate.BinaryPath)
}

// providePlanApplyRunner reads the terraform binary path from config (empty =
// "terraform" on PATH).
func providePlanApplyRunner(
	execAdapter *terramate.ExecAdapter,
	credentialResolver *repo.LocalResolver,
	cfg *config.Config,
) *terramate.PlanApplyRunner {
	return terramate.NewPlanApplyRunner(execAdapter, credentialResolver, cfg.Terramate.TerraformPath)
}

// provideSecretStore builds the W5 unified credential store. It reads
// AETHER_SECRET_KEY; when missing, dev mode auto-generates a random key (with
// a WARN log). Production MUST pin the key.
func provideSecretStore(baseLogger *zap.Logger) (*secrets.SecretStore, error) {
	return secrets.NewSecretStore(baseLogger, true)
}

// provideResolver constructs the orchestrator resolver and hands it the
// sealed box (D51) so sensitive values are unsealed into PlanCtx.SecretVars
// at plan/apply/destroy time.
func provideResolver(pool *pgxpool.Pool, secretBox *secrets.Box) *orchestrator.Resolver {
	orchestratorResolver := orchestrator.NewResolver(pool)
	orchestratorResolver.SetSecretBox(secretBox)
	return orchestratorResolver
}

// providePipeline constructs the orchestrator pipeline, passing the shared
// collaborators wherever the pipeline asks for them under several interface
// names, and wires the D48 reconciling-stage inventory collector (same runner
// + repo).
func providePipeline(
	codeGen *codegen.Generator,
	planApplyRunner *terramate.PlanApplyRunner,
	wsManager *workspace.Manager,
	lifecycleRepo *repo.LifecycleRepo,
	eventLogger orchestrator.EventLogger,
	orchestratorResolver *orchestrator.Resolver,
) *orchestrator.Pipeline {
	pipeline := orchestrator.NewPipeline(
		codeGen,              // CodeGenerator
		planApplyRunner,      // TerramateRunner
		wsManager,            // WorkspaceManager
		lifecycleRepo,        // RequestStore
		eventLogger,          // EventLogger
		orchestratorResolver, // CodegenInputResolver
		lifecycleRepo,        // PlanArtifactStore
		orchestratorResolver, // PlanCtxResolver
		lifecycleRepo,        // ApprovalRunCreator (W8-A)
		lifecycleRepo,        // StackRecorder (W8 P0-1)
		lifecycleRepo,        // MergePusher (W12)
	)
	pipeline.SetInventoryCollector(planApplyRunner, lifecycleRepo)
	return pipeline
}

// provideLifecycleHandler constructs the lifecycle handler and attaches the
// collaborators that are expressed as setters rather than constructor
// parameters: the W17 destroy path and the D51 sealed box.
func provideLifecycleHandler(
	pool *pgxpool.Pool,
	pipeline *orchestrator.Pipeline,
	approvalService *orchestrator.ApprovalService,
	planApplyRunner *terramate.PlanApplyRunner,
	lifecycleRepo *repo.LifecycleRepo,
	orchestratorResolver *orchestrator.Resolver,
	secretBox *secrets.Box,
) *connectapi.LifecycleHandler {
	lifecycleHandler := connectapi.NewLifecycleHandler(pool, pipeline, approvalService)
	lifecycleHandler.SetDestroyCollaborators(planApplyRunner, lifecycleRepo, orchestratorResolver)
	lifecycleHandler.SetSecretBox(secretBox)
	return lifecycleHandler
}

// allProviders aggregates every layer's ProviderSet plus the composition-root
// providers above. Adding a new package means adding its ProviderSet here —
// nothing else changes unless the package needs config-sourced values or
// setter wiring.
//
// Interface bindings (one concrete type, several consumer interfaces):
//   - *repo.LifecycleRepo is the RequestStore / EventRecorder /
//     ApprovalDecisionRecorder the orchestrator's constructors ask for (its
//     five other roles are passed by providePipeline / provideResolver which
//     see the concrete type);
//   - *repo.LocalResolver is the CredentialResolver the registry service and
//     the terramate runner ask for.
var allProviders = wire.NewSet(
	data.ProviderSet,
	core.ProviderSet,
	api.ProviderSet,
	connectapi.ProviderSet,
	server.ProviderSet,
	provideLogger,
	provideBaseLogger,
	provideAppContext,
	provideEventBus,
	provideWorkspaceManager,
	provideLifecycleRepo,
	provideExecAdapter,
	providePlanApplyRunner,
	provideSecretStore,
	secrets.NewBox,
	provideResolver,
	providePipeline,
	provideLifecycleHandler,
	wire.Bind(new(orchestrator.RequestStore), new(*repo.LifecycleRepo)),
	wire.Bind(new(orchestrator.EventRecorder), new(*repo.LifecycleRepo)),
	wire.Bind(new(orchestrator.ApprovalDecisionRecorder), new(*repo.LifecycleRepo)),
	wire.Bind(new(repo.CredentialResolver), new(*repo.LocalResolver)),
	wire.Struct(new(App), "*"),
)

// InitializeApp builds the server app via wire. cfg is loaded by main.go
// (before wire) from flags + env + yaml — wire receives it as a bound value.
func InitializeApp(cfg *config.Config) (*App, func(), error) {
	wire.Build(allProviders)
	return nil, nil, nil
}
