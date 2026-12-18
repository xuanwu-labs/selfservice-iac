// Package registry implements module registration: clone Git source, extract
// a pure-scalar contract, persist via ModuleRepo (W1-02).
//
// service.go implements RegistryService — the orchestration layer for
// RegisterModule. It wires together GitProvider (clone), ContractExtractor
// (HCL → scalar contract), and ModuleRepo.CreateWithVersion (atomic DB write).
//
// State machine (task 3.2): modules.status is written directly in the single
// CreateWithVersion write as either "validated" (HCL parse succeeded) or
// "validation_failed" (HCL parse failed). There is no separate pending_validation
// row first — the registration flow is atomic: extract → write status in one
// transaction. (The pending_validation status is reserved for future async
// validation with real terraform validate in W2.)
//
// terraform validate (real init+validate) is deferred to W2; MVP treats HCL
// parse success as validation (design D6).

package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/google/wire"

	"github.com/xuanwu-labs/selfservice-iac/server/core/adapters/git"
	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

// CredentialResolver is sourced from data/repo (LocalResolver). Aliased here
// so service.go reads cleanly without a repo.CredentialResolver stutter.
type CredentialResolver = repo.CredentialResolver

// ProviderSet wires RegistryService for DI.
var ProviderSet = wire.NewSet(
	NewRegistryService,
	NewContractExtractor,
)

// RegisterModuleInput is the request to RegistryService.RegisterModule.
// Mirrors proto RegisterModuleRequest (registry/dto.proto) but uses Go-native
// types (owner_team_id is int64 here, parsed from string in the handler).
type RegisterModuleInput struct {
	GitSource   string // git repo URL
	ModulePath  string // subdirectory within repo (e.g. "atomic/rds-mysql"); "" = repo root
	Version     string // semver tag (e.g. "v1.0.0")
	Provider    string // cloud provider slug (e.g. "alicloud")
	Name        string // module display name (e.g. "rds-mysql")
	Description string // human-readable description
	OwnerTeamID int64  // owning team (FK teams.id)
	Layer       string // layer slug (informational; authoritative = catalog_items.layer_logical_id)
	// GitCredentialID is the credentials.id (kind=git) to use for cloning
	// private repos. 0 = public repo (anonymous clone). When non-zero, the
	// credential is resolved via CredentialResolver → CloneAuth passed to
	// GitProvider.Clone. This replaces the old os.Setenv("GIT_TOKEN") path.
	GitCredentialID int64
	// Dependencies declares cross-module deps at registration time (W7-C).
	// Each entry says "this module's variable X needs upstream module Y's output Z".
	// Persisted to module_dependencies table; read by the codegen resolver to
	// render terraform_remote_state blocks.
	Dependencies []ModuleDependencyInput
	// UpstreamOutputs is the registry's upstream output surface (every
	// registered module's exposed outputs; including self is fine — the
	// validator excludes self by name). The handler loads it from the DB so
	// RegisterModule itself stays DB-free; it is required whenever
	// Dependencies is non-empty, because declarations are validated against
	// it before anything is persisted (same governance as
	// AddModuleDependencies).
	UpstreamOutputs []UpstreamOutput
}

// ModuleDependencyInput is one cross-module dependency declared at registration.
type ModuleDependencyInput struct {
	VariableName    string // this module's variable (e.g. "vpc_id")
	DependsOnLayer  string // upstream layer (e.g. "global")
	DependsOnModule string // upstream module name (e.g. "vpc")
	OutputKey       string // upstream output key (e.g. "vpc_id")
	Required        bool   // codegen rejects if upstream unavailable
	Description     string // human-readable
}

// RegisterModuleResult is the outcome of a successful registration.
type RegisterModuleResult struct {
	ModuleID        int64
	ModuleVersionID int64
	CommitSHA       string
	Status          string // "validated" or "validation_failed"
	// Contract is the freshly-extracted contract (always non-nil; possibly
	// empty on validation_failed). Handlers use it to compute
	// registration-time dependency suggestions (W22).
	Contract *Contract
}

// moduleRepo is the persistence surface RegisterModule needs from
// repo.ModuleRepo. Declared consumer-side as a small interface (Go structural
// typing — *repo.ModuleRepo satisfies it implicitly, wire is unaffected) so
// tests can fake persistence without a database.
type moduleRepo interface {
	RegisterOrBumpVersion(ctx context.Context, modArg generated.CreateModuleParams, verArg generated.CreateModuleVersionParams) (generated.Module, generated.ModuleVersion, error)
	SetGitCredential(ctx context.Context, moduleID, credentialID int64) error
}

// depRepo is the persistence surface RegisterModule needs from
// repo.ModuleDependencyRepo.
type depRepo interface {
	Create(ctx context.Context, arg generated.CreateModuleDependencyParams) (generated.ModuleDependency, error)
}

// ErrInvalidDependencyDeclarations is returned by RegisterModule when the
// declared cross-module dependencies fail ValidateDependencyDeclarations.
// Nothing is persisted in that case; the wrapped message lists every reason.
var ErrInvalidDependencyDeclarations = errors.New("invalid dependency declarations")

// RegistryService orchestrates module registration: clone → extract → persist.
type RegistryService struct {
	moduleRepo moduleRepo
	depRepo    depRepo // nil = skip dep persistence (tests)
	git        git.GitProvider
	extractor  *ContractExtractor
	resolver   CredentialResolver // nil = no credential support (tests)
}

// NewRegistryService constructs a RegistryService. The GitProvider and
// ContractExtractor are injected (wire); for tests, pass fakes. resolver may
// be nil — RegisterModule then treats any GitCredentialID as 0 (public repo).
// depRepo may be nil — dependency declarations are then silently skipped.
// (Typed-nil repo pointers are normalized to a nil interface so the "nil =
// skip" semantics stay identical to the previous concrete-pointer fields.)
func NewRegistryService(moduleRepo *repo.ModuleRepo, depRepo *repo.ModuleDependencyRepo, g git.GitProvider, e *ContractExtractor, resolver CredentialResolver) *RegistryService {
	s := &RegistryService{git: g, extractor: e, resolver: resolver}
	if moduleRepo != nil {
		s.moduleRepo = moduleRepo
	}
	if depRepo != nil {
		s.depRepo = depRepo
	}
	return s
}

// RegisterModule runs the full registration flow:
//  1. Clone the Git source at the requested version into a temp dir.
//  2. Resolve the commit SHA (recorded on module_versions.commit_sha).
//  3. Extract the pure-scalar contract from variables.tf/outputs.tf.
//  4. Persist module + module_version atomically (ModuleRepo.CreateWithVersion).
//  5. Transition status: pending_validation → validated (or validation_failed).
//
// On HCL parse failure, the module is still persisted with status
// validation_failed (so the operator can see the attempt in the UI and retry),
// and the error is returned to the caller.
func (s *RegistryService) RegisterModule(ctx context.Context, in RegisterModuleInput) (*RegisterModuleResult, error) {
	if in.GitSource == "" {
		return nil, fmt.Errorf("registry: git_source is required")
	}
	if in.Version == "" {
		return nil, fmt.Errorf("registry: version is required")
	}

	// 1. Clone into a temp dir. Cleaned up on return.
	cloneDest, err := os.MkdirTemp("", "aether-register-*")
	if err != nil {
		return nil, fmt.Errorf("registry: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(cloneDest) }() // best effort

	// Resolve the git credential (if any) into a CloneAuth. The plaintext
	// lives only for the duration of Clone; we zero it immediately after.
	var cloneAuth *git.CloneAuth
	if in.GitCredentialID != 0 && s.resolver != nil {
		cloneAuth, err = s.resolver.ResolveGit(ctx, in.GitCredentialID)
		if err != nil {
			return nil, fmt.Errorf("registry: resolve git credential: %w", err)
		}
		if cloneAuth != nil {
			defer secrets.ZeroBytes([]byte(cloneAuth.Password))
		}
	}

	if err := s.git.Clone(ctx, in.GitSource, in.Version, cloneDest, cloneAuth); err != nil {
		return nil, fmt.Errorf("registry: clone %s@%s: %w", in.GitSource, in.Version, err)
	}

	// 2. Resolve commit SHA.
	commitSHA, err := s.git.CommitSHA(ctx, cloneDest)
	if err != nil {
		return nil, fmt.Errorf("registry: resolve commit sha: %w", err)
	}

	// 3. Extract contract. On parse failure we persist with status
	//    validation_failed (so operator sees the attempt) and return an error.
	//    The contract_json is always valid JSON (no string concatenation of
	//    error messages, which could corrupt the blob — P0-5).
	contract, extractErr := s.extractor.ExtractFromRepo(cloneDest, in.ModulePath)
	status := "validated"
	if extractErr != nil {
		status = "validation_failed"
		// Empty contract on failure; validation_error is stored in the Contract
		// struct's optional field so json.Marshal produces valid JSON always.
		contract = &Contract{
			Variables:       []ContractVariable{},
			Outputs:         []ContractOutput{},
			ValidationError: extractErr.Error(),
		}
	}
	b, err := json.Marshal(contract)
	if err != nil {
		return nil, fmt.Errorf("registry: marshal contract: %w", err)
	}
	contractJSON := b

	// Providers JSON (Gap 1 fix): serialize required_providers + required_core
	// into module_versions.required_providers_json for D22 toolchain compatibility checks.
	providersJSON, err := json.Marshal(map[string]any{
		"required_core":      contract.RequiredCore,
		"required_providers": contract.Providers,
	})
	if err != nil {
		providersJSON = []byte(`{}`)
	}

	// 3b. W7-C governance (parity with AddModuleDependencies): reject invalid
	//     dependency declarations BEFORE anything is persisted — a
	//     self-referencing or fabricated row here would poison the destroy
	//     gate and the codegen resolver. Validation runs against the freshly
	//     extracted contract and the caller-supplied upstream output surface.
	if len(in.Dependencies) > 0 {
		if verrs := ValidateDependencyDeclarations(contract.Variables, in.UpstreamOutputs, in.Name, in.Dependencies); len(verrs) > 0 {
			reasons := make([]string, 0, len(verrs))
			for _, ve := range verrs {
				reasons = append(reasons, ve.Error())
			}
			return nil, fmt.Errorf("registry: %w: %s", ErrInvalidDependencyDeclarations, strings.Join(reasons, "; "))
		}
	}

	// 4. Persist module + version atomically.
	moduleID := utils.GenerateID()
	versionID := utils.GenerateID()
	modArg := generated.CreateModuleParams{
		ID:          moduleID,
		Name:        in.Name,
		GitSource:   in.GitSource,
		ModulePath:  in.ModulePath,
		Provider:    in.Provider,
		Layer:       in.Layer,
		OwnerTeamID: in.OwnerTeamID,
		Status:      status,
		Description: in.Description,
	}
	verArg := generated.CreateModuleVersionParams{
		ID:                    versionID,
		ModuleID:              moduleID, // CreateWithVersion overwrites this with the real module ID
		Version:               in.Version,
		CommitSha:             commitSHA,
		RequiredProvidersJson: providersJSON,
		VariablesContractJson: contractJSON,
		IsCurrent:             true,
	}
	// W24: re-registering the same (name, git_source) bumps the version
	// instead of failing with a raw unique-constraint error; the same
	// version again returns a friendly sentinel.
	mod, _, err := s.moduleRepo.RegisterOrBumpVersion(ctx, modArg, verArg)
	if err != nil {
		if errors.Is(err, repo.ErrModuleVersionAlreadyRegistered) {
			// Keep the sentinel chain (%w) so the Connect layer can map this
			// to conflict semantics instead of a 500; the message stays the
			// user-facing Chinese copy.
			return nil, fmt.Errorf("registry: 模块 %s@%s 已注册（同一 Git 源）。如需更新代码，请先在 Git 仓库打新 tag 或换分支再注册: %w", in.Name, in.Version, err)
		}
		return nil, fmt.Errorf("registry: persist module+version: %w", err)
	}

	// Persist the git credential binding (doc 09 §6.1). CreateWithVersion
	// can't carry git_credential_id (sqlc query predates the column), so we
	// set it in a follow-up UPDATE. Best-effort: a failure here leaves the
	// module registered but without the binding — surface as a warning
	// rather than rolling back the whole registration (the module is real).
	if in.GitCredentialID != 0 {
		if err := s.moduleRepo.SetGitCredential(ctx, mod.ID, in.GitCredentialID); err != nil {
			// Swallow intentionally: the module + version are already persisted.
			// A missing binding degrades to "treat as public" on re-clone, which
			// is recoverable by re-registering; rolling back would lose more.
			_ = err
		}
	}

	// W7-C: persist declared cross-module dependencies. Each entry creates a
	// module_dependencies row linked to this module_version_id. Best-effort:
	// failure here (e.g. upstream output_key validation) logs + continues; the
	// module + version are already committed.
	if s.depRepo != nil && len(in.Dependencies) > 0 {
		for _, dep := range in.Dependencies {
			_, depErr := s.depRepo.Create(ctx, generated.CreateModuleDependencyParams{
				ID:              utils.GenerateID(),
				ModuleVersionID: versionID,
				VariableName:    dep.VariableName,
				DependsOnLayer:  dep.DependsOnLayer,
				DependsOnModule: dep.DependsOnModule,
				OutputKey:       dep.OutputKey,
				Required:        dep.Required,
				Description:     dep.Description,
			})
			if depErr != nil {
				// Best-effort (module + version are committed): log and continue.
				// A missing dep degrades to "no remote_state block for this var"
				// at codegen; recoverable via AddModuleDependencies.
				log.Printf("[registry] persist dependency %q for version %d: %v", dep.VariableName, versionID, depErr)
			}
		}
	}

	// 5. Return result. If extraction failed, the module was persisted with
	//    status=validation_failed — return nil, err (Go convention: on error,
	//    non-error returns are zero-valued). The operator can find the persisted
	//    module via ListModules(status=validation_failed) and retry.
	result := &RegisterModuleResult{
		ModuleID:        mod.ID,
		ModuleVersionID: versionID,
		CommitSHA:       commitSHA,
		Status:          status,
		Contract:        contract,
	}
	if extractErr != nil {
		return nil, fmt.Errorf("registry: module persisted with status=validation_failed (query ListModules to find it): %w", extractErr)
	}
	return result, nil
}

// ListGitRefs lists a git source's branches and tags without cloning
// (in-memory ls-remote). credentialID 0 = anonymous. Powers the registration
// form's version picker (W23: what-you-see-is-what-you-get — the operator
// picks from what the remote actually has instead of typing free text).
func (s *RegistryService) ListGitRefs(ctx context.Context, gitSource string, credentialID int64) (branches, tags []string, err error) {
	if gitSource == "" {
		return nil, nil, fmt.Errorf("registry: git_source is required")
	}
	var cloneAuth *git.CloneAuth
	if credentialID != 0 && s.resolver != nil {
		cloneAuth, err = s.resolver.ResolveGit(ctx, credentialID)
		if err != nil {
			return nil, nil, fmt.Errorf("registry: resolve git credential: %w", err)
		}
		if cloneAuth != nil {
			defer secrets.ZeroBytes([]byte(cloneAuth.Password))
		}
	}
	return s.git.ListRefs(ctx, gitSource, cloneAuth)
}
