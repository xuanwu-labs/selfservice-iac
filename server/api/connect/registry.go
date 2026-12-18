// Package connect implements Connect-RPC handlers for Aether's business APIs.
//
// registry.go implements RegistryAdminServiceHandler, wiring proto requests to
// core/registry.RegistryService. This is the Admin-layer surface (requires
// admin role, enforced by Connect interceptor — see api/connect/middleware).

package connect

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	platformerrors "github.com/xuanwu-labs/selfservice-iac/server/internal/errors"
	commonv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/common"
	registryv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/registry"
	registryv1connect "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/registry/registryv1connect"
)

// RegistryHandler implements the RegistryAdminService Connect RPC.
//
// The service field is used by RegisterModule (which drives clone+extract+
// persist through RegistryService). The pool is used for the read/list paths
// (ListModules/GetModule) and for DeprecateModule, which all touch the modules
// table directly. Raw SQL is used for the reads because the sqlc-generated
// Module struct does not include the module_path column (the live schema added
// module_path in migration 003 after sqlc was generated; regenerating sqlc is
// out of scope for this MVP integration fix).
type RegistryHandler struct {
	registryv1connect.UnimplementedRegistryAdminServiceHandler
	svc  *registry.RegistryService
	pool *pgxpool.Pool
}

// Compile-time check.
var _ registryv1connect.RegistryAdminServiceHandler = (*RegistryHandler)(nil)

// NewRegistryHandler returns a RegistryHandler ready to register on a mux.
// The pool is required for ListModules/GetModule/DeprecateModule; pass nil only
// in unit tests that exercise RegisterModule exclusively.
func NewRegistryHandler(svc *registry.RegistryService, pool *pgxpool.Pool) *RegistryHandler {
	return &RegistryHandler{svc: svc, pool: pool}
}

// moduleRow mirrors the modules table columns we surface in the proto Module
// message. It intentionally includes module_path, which the sqlc-generated
// Module struct omits. created_at / updated_at are NOT NULL in the schema, so
// plain time.Time works with pgx.RowToStructByName.
type moduleRow struct {
	ID          int64     `db:"id"`
	Name        string    `db:"name"`
	GitSource   string    `db:"git_source"`
	ModulePath  string    `db:"module_path"`
	Provider    string    `db:"provider"`
	Status      string    `db:"status"`
	Description string    `db:"description"`
	OwnerTeamID int64     `db:"owner_team_id"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
	// W8: version + contract summary (LEFT JOIN module_versions).
	VersionID     int64  `db:"version_id"`
	Version       string `db:"version"`
	CommitSHA     string `db:"commit_sha"`
	ContractJSON  []byte `db:"variables_contract_json"`
	ProvidersJSON []byte `db:"providers_json"`
}

// moduleSelectColumns is the canonical column list for module reads, WITH a
// LEFT JOIN to the current module_versions row so the list includes contract
// summary (var/output counts, providers, version info). Ordered to match
// moduleRow field tags so pgx.RowToStructByName works.
const moduleSelectColumns = `m.id, m.name, m.git_source, m.module_path, m.provider, m.status, m.description,
	m.owner_team_id, m.created_at, m.updated_at,
	COALESCE(mv.id, 0) AS version_id,
	COALESCE(mv.version, '') AS version,
	COALESCE(mv.commit_sha, '') AS commit_sha,
	COALESCE(mv.variables_contract_json, '[]'::jsonb) AS variables_contract_json,
	COALESCE(mv.required_providers_json, '{}'::jsonb) AS providers_json`

// RegisterModule handles module registration: clones Git source, extracts the
// scalar contract, and persists module + version atomically.
func (h *RegistryHandler) RegisterModule(
	ctx context.Context,
	req *connect.Request[registryv1.RegisterModuleRequest],
) (*connect.Response[registryv1.RegisterModuleResponse], error) {
	in := req.Msg

	// proto OwnerTeamId is string; DB expects int64 (snowflake). Parse.
	ownerTeamID, err := strconv.ParseInt(in.OwnerTeamId, 10, 64)
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"owner_team_id must be a numeric snowflake ID, got %q", in.OwnerTeamId)
	}

	// W5 git credential injection (doc 06 §4a Path A). The frontend sends an
	// optional x-git-credential-id Connect header (set by the api.ts transport
	// interceptor when the operator selects a credential in the register
	// form). The id resolves to a CloneAuth via CredentialResolver and is
	// passed to GitProvider.Clone. This replaces the old race-prone
	// os.Setenv("GIT_TOKEN") global-env mutation.
	var gitCredentialID int64
	if raw := req.Header().Get("x-git-credential-id"); raw != "" {
		gitCredentialID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
				"x-git-credential-id must be a numeric snowflake ID, got %q", raw)
		}
	}

	// W7-C: map proto dependencies to service-level input.
	deps := make([]registry.ModuleDependencyInput, 0, len(in.Dependencies))
	for _, d := range in.Dependencies {
		deps = append(deps, registry.ModuleDependencyInput{
			VariableName:    d.VariableName,
			DependsOnLayer:  d.DependsOnLayer,
			DependsOnModule: d.DependsOnModule,
			OutputKey:       d.OutputKey,
			Required:        d.Required,
			Description:     d.Description,
		})
	}

	// W7-C governance: the service validates declarations against the
	// registry's upstream output surface before persisting anything (same
	// pure validator as AddModuleDependencies). Load it only when deps are
	// declared; self is excluded by name inside the validator, so pass 0 to
	// include every module (a version bump re-registers an existing name).
	var upstreams []registry.UpstreamOutput
	if len(deps) > 0 {
		if h.pool == nil {
			return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
				"registry handler has no db pool configured")
		}
		var uoErr error
		if upstreams, uoErr = h.upstreamOutputs(ctx, 0); uoErr != nil {
			return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
				"load upstream outputs: %v", uoErr)
		}
	}

	result, err := h.svc.RegisterModule(ctx, registry.RegisterModuleInput{
		GitSource:       in.GitSource,
		ModulePath:      in.ModulePath,
		Version:         in.Version,
		Provider:        in.Provider,
		Name:            in.Name,
		Description:     in.Description,
		OwnerTeamID:     ownerTeamID,
		GitCredentialID: gitCredentialID,
		Layer:           "", // Layer inferred from module_path or set via separate call; MVP leaves empty (catalog_items.layer_logical_id is authoritative).
		Dependencies:    deps,
		UpstreamOutputs: upstreams,
	})
	if err != nil {
		// Sentinel-aware mapping: duplicate version → conflict semantics,
		// invalid dependency declarations → SCHEMA_INVALID, rest → INTERNAL.
		return nil, mapRegisterModuleError(err)
	}

	// Build the Module proto message for the response.
	statusVal := commonv1.ModuleStatus_MODULE_STATUS_PENDING_VALIDATION
	switch result.Status {
	case "validated":
		statusVal = commonv1.ModuleStatus_MODULE_STATUS_VALIDATED
	case "validation_failed":
		statusVal = commonv1.ModuleStatus_MODULE_STATUS_VALIDATION_FAILED
	}
	res := connect.NewResponse(&registryv1.RegisterModuleResponse{
		Module: &registryv1.Module{
			Id:          strconv.FormatInt(result.ModuleID, 10),
			Name:        in.Name,
			Description: in.Description,
			GitSource:   in.GitSource,
			Provider:    in.Provider,
			ModulePath:  in.ModulePath,
			OwnerTeamId: in.OwnerTeamId,
			Status:      statusVal,
			// Surface the freshly-created version so the operator sees what was
			// pinned. The dedicated module_version_id field below is the canonical
			// handle for PublishCatalogItem.
			Versions: []*registryv1.ModuleVersion{
				{
					Version:      in.Version,
					CommitSha:    result.CommitSHA,
					RegisteredAt: time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z"),
				},
			},
		},
		ModuleVersionId: strconv.FormatInt(result.ModuleVersionID, 10),
	})

	// W22: backend-computed dependency suggestions — name-match the fresh
	// contract's variables against other registered modules' outputs. The
	// operator confirms via AddModuleDependencies; nothing is persisted here.
	if res.Msg.SuggestedDependencies, err = h.suggestDependencies(ctx, result.ModuleID, in.Name, result.Contract, deps); err != nil {
		// Suggestions are advisory — never fail the registration over them.
		res.Msg.SuggestedDependencies = nil
	}
	return res, nil
}

// upstreamOutputs loads every OTHER registered module's exposed outputs
// (current version contract + authoritative layer from catalog_items). It
// backs both suggestion matching and declaration validation.
func (h *RegistryHandler) upstreamOutputs(ctx context.Context, excludeModuleID int64) ([]registry.UpstreamOutput, error) {
	rows, err := h.pool.Query(ctx,
		`SELECT m.name, COALESCE(ci.layer_logical_id, 'global'), mv.variables_contract_json
		 FROM modules m
		 JOIN module_versions mv ON mv.module_id = m.id AND mv.is_current
		 LEFT JOIN catalog_items ci ON ci.module_version_id = mv.id AND ci.deleted_at IS NULL
		 WHERE m.deleted_at IS NULL AND m.id <> $1`, excludeModuleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	upstreams := make([]registry.UpstreamOutput, 0, 8)
	for rows.Next() {
		var name, layer string
		var contractJSON []byte
		if err := rows.Scan(&name, &layer, &contractJSON); err != nil {
			return nil, err
		}
		var c registry.Contract
		if err := json.Unmarshal(contractJSON, &c); err != nil {
			continue // malformed contract on some other module — skip, not fatal
		}
		for _, o := range c.Outputs {
			upstreams = append(upstreams, registry.UpstreamOutput{ModuleName: name, Layer: layer, OutputKey: o.Name})
		}
	}
	return upstreams, rows.Err()
}

// suggestDependencies assembles the upstream-output lookup from the registry
// (modules + current contracts + catalog layer) and runs the pure matcher.
func (h *RegistryHandler) suggestDependencies(
	ctx context.Context, selfModuleID int64, selfName string,
	contract *registry.Contract, declared []registry.ModuleDependencyInput,
) ([]*registryv1.ModuleDependency, error) {
	if h.pool == nil || contract == nil {
		return nil, nil
	}
	upstreams, err := h.upstreamOutputs(ctx, selfModuleID)
	if err != nil {
		return nil, err
	}
	declaredSet := make(map[string]bool, len(declared))
	for _, d := range declared {
		declaredSet[d.VariableName] = true
	}
	sugg := registry.SuggestDependencies(selfName, contract.Variables, declaredSet, upstreams)
	out := make([]*registryv1.ModuleDependency, 0, len(sugg))
	for i := range sugg {
		s := sugg[i]
		out = append(out, &registryv1.ModuleDependency{
			VariableName:    s.VariableName,
			Description:     s.Description,
			DependsOnLayer:  s.DependsOnLayer,
			DependsOnModule: s.DependsOnModule,
			OutputKey:       s.OutputKey,
			Required:        s.Required,
		})
	}
	return out, nil
}

// ListGitRefs lists a git source's branches and tags (ls-remote, no clone)
// for the registration form's version picker (W23).
func (h *RegistryHandler) ListGitRefs(
	ctx context.Context,
	req *connect.Request[registryv1.ListGitRefsRequest],
) (*connect.Response[registryv1.ListGitRefsResponse], error) {
	in := req.Msg
	if in.GetGitSource() == "" {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"git_source is required")
	}
	credID := int64(0)
	if raw := in.GetCredentialId(); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
				"credential_id must be a numeric snowflake ID, got %q", raw)
		}
		credID = v
	}
	branches, tags, err := h.svc.ListGitRefs(ctx, in.GetGitSource(), credID)
	if err != nil {
		// Upstream git failure — internal semantics. Git errors embed local
		// machine detail (temp clone paths, stderr), so the client gets a
		// generic message and the raw error goes to the server log only.
		log.Printf("[registry] list git refs for %q: %v", in.GetGitSource(), err)
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"%s", gitRefsFailureMessage(err))
	}
	return connect.NewResponse(&registryv1.ListGitRefsResponse{Branches: branches, Tags: tags}), nil
}

// AddModuleDependencies appends dependency declarations to an existing module
// version (W22): the confirm path for registration-time suggestions and the
// backfill path for modules registered before suggestions existed.
// Already-declared variable names are skipped idempotently.
func (h *RegistryHandler) AddModuleDependencies(
	ctx context.Context,
	req *connect.Request[registryv1.AddModuleDependenciesRequest],
) (*connect.Response[registryv1.AddModuleDependenciesResponse], error) {
	if h.pool == nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"registry handler has no db pool configured")
	}
	in := req.Msg
	versionID, err := strconv.ParseInt(in.GetModuleVersionId(), 10, 64)
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"module_version_id must be a numeric snowflake ID, got %q", in.GetModuleVersionId())
	}
	var exists bool
	if err := h.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_versions WHERE id = $1)`, versionID).Scan(&exists); err != nil || !exists {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_MODULE_VERSION_NOT_FOUND, connect.CodeNotFound,
			"module version %q not found", in.GetModuleVersionId())
	}

	// W22 governance: validate declarations against the declaring module's
	// contract and the registry's upstream output surface (rejects unknown
	// variables, self-references, unknown upstream modules / output keys).
	var selfName string
	var selfContractJSON []byte
	if qErr := h.pool.QueryRow(ctx,
		`SELECT m.name, mv.variables_contract_json FROM module_versions mv
		 JOIN modules m ON m.id = mv.module_id WHERE mv.id = $1`, versionID).Scan(&selfName, &selfContractJSON); qErr != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"load module version: %v", qErr)
	}
	var selfContract registry.Contract
	if uErr := json.Unmarshal(selfContractJSON, &selfContract); uErr != nil {
		selfContract = registry.Contract{Variables: []registry.ContractVariable{}, Outputs: []registry.ContractOutput{}}
	}
	upstreams, uoErr := h.upstreamOutputs(ctx, 0) // include every module; self is excluded by name in the validator
	if uoErr != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"load upstream outputs: %v", uoErr)
	}
	toAdd := make([]registry.ModuleDependencyInput, 0, len(in.GetDependencies()))
	for _, d := range in.GetDependencies() {
		if d == nil || d.GetVariableName() == "" || d.GetDependsOnModule() == "" || d.GetOutputKey() == "" {
			continue
		}
		toAdd = append(toAdd, registry.ModuleDependencyInput{
			VariableName:    d.GetVariableName(),
			DependsOnLayer:  d.GetDependsOnLayer(),
			DependsOnModule: d.GetDependsOnModule(),
			OutputKey:       d.GetOutputKey(),
			Required:        d.GetRequired(),
			Description:     d.GetDescription(),
		})
	}
	if verrs := registry.ValidateDependencyDeclarations(selfContract.Variables, upstreams, selfName, toAdd); len(verrs) > 0 {
		msgs := make([]string, 0, len(verrs))
		for _, ve := range verrs {
			msgs = append(msgs, ve.Error())
		}
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"依赖声明校验失败：%s", strings.Join(msgs, "；"))
	}

	// Existing variable names on this version — skip them (idempotent append).
	existing := map[string]bool{}
	rows, err := h.pool.Query(ctx, `SELECT variable_name FROM module_dependencies WHERE module_version_id = $1`, versionID)
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"load existing dependencies: %v", err)
	}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal, "scan: %v", err)
		}
		existing[v] = true
	}
	rows.Close()

	added := int32(0)
	inserted := make([]*registryv1.ModuleDependency, 0, len(toAdd))
	for _, d := range toAdd {
		if existing[d.VariableName] {
			continue
		}
		if _, iErr := h.pool.Exec(ctx,
			`INSERT INTO module_dependencies (id, module_version_id, variable_name, depends_on_layer, depends_on_module, output_key, required, description, created_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())`,
			utils.GenerateID(), versionID, d.VariableName, d.DependsOnLayer, d.DependsOnModule, d.OutputKey, d.Required, d.Description); iErr != nil {
			return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
				"insert dependency %q: %v", d.VariableName, iErr)
		}
		existing[d.VariableName] = true
		added++
		inserted = append(inserted, &registryv1.ModuleDependency{
			VariableName:    d.VariableName,
			Description:     d.Description,
			DependsOnLayer:  d.DependsOnLayer,
			DependsOnModule: d.DependsOnModule,
			OutputKey:       d.OutputKey,
			Required:        d.Required,
		})
	}
	return connect.NewResponse(&registryv1.AddModuleDependenciesResponse{Added: added, Dependencies: inserted}), nil
}

// ListModules returns all non-deleted modules. Phase 1 ignores pagination and
// the provider/status filters (the proto fields are accepted but not applied);
// the result set is small enough that client-side filtering is fine.
func (h *RegistryHandler) ListModules(
	ctx context.Context,
	_ *connect.Request[registryv1.ListModulesRequest],
) (*connect.Response[registryv1.ListModulesResponse], error) {
	if h.pool == nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"registry handler has no db pool configured")
	}

	rows, err := h.pool.Query(ctx,
		`SELECT `+moduleSelectColumns+` FROM modules m LEFT JOIN module_versions mv ON mv.module_id = m.id AND mv.is_current = TRUE WHERE m.deleted_at IS NULL ORDER BY name`)
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"list modules: %v", err)
	}
	defer rows.Close()
	mods, err := pgx.CollectRows(rows, pgx.RowToStructByName[moduleRow])
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"collect modules: %v", err)
	}

	vids := make([]int64, 0, len(mods))
	for i := range mods {
		if mods[i].VersionID > 0 {
			vids = append(vids, mods[i].VersionID)
		}
	}
	depsByVer, err := h.loadDependencies(ctx, vids)
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"load module dependencies: %v", err)
	}
	out := make([]*registryv1.Module, 0, len(mods))
	for i := range mods {
		out = append(out, moduleRowToProto(&mods[i], depsByVer[mods[i].VersionID]))
	}
	return connect.NewResponse(&registryv1.ListModulesResponse{Modules: out}), nil
}

// GetModule returns a single module by id.
func (h *RegistryHandler) GetModule(
	ctx context.Context,
	req *connect.Request[registryv1.GetModuleRequest],
) (*connect.Response[registryv1.GetModuleResponse], error) {
	if h.pool == nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"registry handler has no db pool configured")
	}
	id, err := strconv.ParseInt(req.Msg.GetModuleId(), 10, 64)
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInvalidArgument,
			"module_id must be numeric, got %q", req.Msg.GetModuleId())
	}

	row, err := h.getModuleByID(ctx, id)
	if err != nil {
		return nil, registryNotFoundOrInternal("module", req.Msg.GetModuleId(), err)
	}
	depsByVer, err := h.loadDependencies(ctx, []int64{row.VersionID})
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"load module dependencies: %v", err)
	}
	return connect.NewResponse(&registryv1.GetModuleResponse{Module: moduleRowToProto(&row, depsByVer[row.VersionID])}), nil
}

// DeprecateModule soft-deletes (or status-deprecates) a module. Per the live
// schema, modules carries a status lifecycle that includes 'deprecated', so we
// flip the status column. If a version is supplied we leave it untouched (the
// proto supports per-version deprecation, but the current schema has no
// per-version status column — Phase 1 deprecates the whole module row).
func (h *RegistryHandler) DeprecateModule(
	ctx context.Context,
	req *connect.Request[registryv1.DeprecateModuleRequest],
) (*connect.Response[registryv1.DeprecateModuleResponse], error) {
	if h.pool == nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"registry handler has no db pool configured")
	}
	id, err := strconv.ParseInt(req.Msg.GetModuleId(), 10, 64)
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInvalidArgument,
			"module_id must be numeric, got %q", req.Msg.GetModuleId())
	}

	tag, err := h.pool.Exec(ctx,
		`UPDATE modules SET status = 'deprecated', updated_at = now() WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"deprecate module: %v", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_MODULE_VERSION_NOT_FOUND, connect.CodeNotFound,
			"module %q not found", req.Msg.GetModuleId())
	}

	row, err := h.getModuleByID(ctx, id)
	if err != nil {
		return nil, registryNotFoundOrInternal("module", req.Msg.GetModuleId(), err)
	}
	// Same contract as GetModule/ListModules: a dependency-load failure is an
	// INTERNAL error, not a silently-degraded 200 response (the old "_ ="
	// discard hid it behind a deprecation that looked fully successful).
	depsByVer, err := h.loadDependencies(ctx, []int64{row.VersionID})
	if err != nil {
		return nil, platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"load module dependencies: %v", err)
	}
	return connect.NewResponse(&registryv1.DeprecateModuleResponse{Module: moduleRowToProto(&row, depsByVer[row.VersionID])}), nil
}

// getModuleByID loads one module row by snowflake id.
func (h *RegistryHandler) getModuleByID(ctx context.Context, id int64) (moduleRow, error) {
	rows, err := h.pool.Query(ctx,
		`SELECT `+moduleSelectColumns+` FROM modules m LEFT JOIN module_versions mv ON mv.module_id = m.id AND mv.is_current = TRUE WHERE m.id = $1 AND m.deleted_at IS NULL`, id)
	if err != nil {
		return moduleRow{}, err
	}
	defer rows.Close()
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[moduleRow])
	if err != nil {
		return moduleRow{}, err
	}
	return r, nil
}

// loadDependencies batch-loads module_dependencies for the given version IDs,
// grouped by version. Feeds ModuleVersion.dependencies so the module-repo
// detail drawer reflects the declared graph (W22 display fix: the data
// always lived in the backend; the proto path simply never returned it).
func (h *RegistryHandler) loadDependencies(ctx context.Context, versionIDs []int64) (map[int64][]*registryv1.ModuleDependency, error) {
	out := make(map[int64][]*registryv1.ModuleDependency)
	if h.pool == nil || len(versionIDs) == 0 {
		return out, nil
	}
	rows, err := h.pool.Query(ctx,
		`SELECT module_version_id, variable_name, COALESCE(description,''), COALESCE(depends_on_layer,''), depends_on_module, output_key, required
		 FROM module_dependencies WHERE module_version_id = ANY($1) ORDER BY variable_name`, versionIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var vid int64
		d := &registryv1.ModuleDependency{}
		if err := rows.Scan(&vid, &d.VariableName, &d.Description, &d.DependsOnLayer, &d.DependsOnModule, &d.OutputKey, &d.Required); err != nil {
			return nil, err
		}
		out[vid] = append(out[vid], d)
	}
	return out, rows.Err()
}

// moduleRowToProto maps a modules row to the proto Module message. int64 IDs
// are stringified per the proto contract; timestamps are RFC3339 strings.
// deps carries the current version's declared dependencies (may be nil).
func moduleRowToProto(m *moduleRow, deps []*registryv1.ModuleDependency) *registryv1.Module {
	out := &registryv1.Module{
		Id:          strconv.FormatInt(m.ID, 10),
		Name:        m.Name,
		Description: m.Description,
		GitSource:   m.GitSource,
		Provider:    m.Provider,
		ModulePath:  m.ModulePath,
		OwnerTeamId: strconv.FormatInt(m.OwnerTeamID, 10),
		Status:      moduleStatusToProto(m.Status),
	}
	if !m.CreatedAt.IsZero() {
		out.CreatedAt = m.CreatedAt.UTC().Format("2006-01-02T15:04:05.000000000Z")
	}
	if !m.UpdatedAt.IsZero() {
		out.UpdatedAt = m.UpdatedAt.UTC().Format("2006-01-02T15:04:05.000000000Z")
	}
	// W8: include version info so the frontend can show version + commit_sha
	// and use module_version_id for PublishCatalogItem.
	if m.VersionID > 0 {
		out.Versions = []*registryv1.ModuleVersion{{
			Id:           strconv.FormatInt(m.VersionID, 10),
			Version:      m.Version,
			CommitSha:    m.CommitSHA,
			RegisteredAt: out.CreatedAt,
			// W15 fix: the SQL fetches the contract but the proto conversion
			// dropped it — the 契约/变量数 UI stayed permanently empty.
			VariablesContractJson: string(m.ContractJSON),
			// W22: declared cross-module deps for the current version.
			Dependencies: deps,
		}}
	}
	return out
}

// moduleStatusToProto maps the DB status string to the proto enum.
func moduleStatusToProto(s string) commonv1.ModuleStatus {
	switch s {
	case "pending_validation":
		return commonv1.ModuleStatus_MODULE_STATUS_PENDING_VALIDATION
	case "validated":
		return commonv1.ModuleStatus_MODULE_STATUS_VALIDATED
	case "validation_failed":
		return commonv1.ModuleStatus_MODULE_STATUS_VALIDATION_FAILED
	case "deprecated":
		return commonv1.ModuleStatus_MODULE_STATUS_DEPRECATED
	}
	return commonv1.ModuleStatus_MODULE_STATUS_UNSPECIFIED
}

// registryNotFoundOrInternal maps a pgx.ErrNoRows to NOT_FOUND and anything
// else to INTERNAL. entity is the human label; id is the caller-provided id.
func registryNotFoundOrInternal(entity, id string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_MODULE_VERSION_NOT_FOUND, connect.CodeNotFound,
			"%s %q not found", entity, id)
	}
	return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
		"load %s %q: %v", entity, id, err)
}
