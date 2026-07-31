// Package orchestrator — resolver.go: CodegenInputResolver + PlanCtxResolver
// implementations.
//
// These live HERE (not in data/repo) because they import codegen + registry,
// which would create an import cycle if placed in data/repo (registry imports
// repo for ModuleRepo). The orchestrator package already imports both, so this
// is the natural home.
//
// W7-B Step 3: Resolve joins catalog_items + module_versions + layers +
// state_backends to build the full codegen.CodegenInput. W7-B: ResolvePlanCtx
// resolves the cloud_account for credential injection.
package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xuanwu-labs/selfservice-iac/server/core/codegen"
	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/core/stackmodel/pathgenerator"
	"github.com/xuanwu-labs/selfservice-iac/server/core/terramate"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

// Resolver is the concrete CodegenInputResolver + PlanCtxResolver. It wraps a
// pool for the JOIN queries and is safe for concurrent use.
type Resolver struct {
	pool *pgxpool.Pool
}

// NewResolver constructs a Resolver.
func NewResolver(pool *pgxpool.Pool) *Resolver {
	return &Resolver{pool: pool}
}

// Compile-time checks that Resolver satisfies both interfaces.
var _ CodegenInputResolver = (*Resolver)(nil)
var _ PlanCtxResolver = (*Resolver)(nil)

// Resolve builds a codegen.CodegenInput from a request row by JOINing
// catalog_items → module_versions → modules + state_backends.
func (r *Resolver) Resolve(ctx context.Context, req Request) (codegen.CodegenInput, error) {
	// 1. catalog_items → module_version_id, defaults, cardinality, layer, component.
	var (
		moduleVersionID                           int64
		defaultsJSON, cardinality, layerLogicalID string
		instanceKey, componentName                string
		instancesJSON                             []byte
	)
	err := r.pool.QueryRow(ctx,
		`SELECT module_version_id, defaults_json, cardinality, layer_logical_id,
		        instance_key, display_name, per_instance_fields_json
		 FROM catalog_items WHERE id = $1`, req.CatalogItemID).
		Scan(&moduleVersionID, &defaultsJSON, &cardinality, &layerLogicalID,
			&instanceKey, &componentName, &instancesJSON)
	if err != nil {
		return codegen.CodegenInput{}, fmt.Errorf("resolver: catalog item %d: %w", req.CatalogItemID, err)
	}

	// 2. module_versions + modules → contract, providers, commit, source.
	var (
		contractJSON, providersJSON     []byte
		commitSHA, gitSource, modulePath string
	)
	err = r.pool.QueryRow(ctx,
		`SELECT mv.variables_contract_json, mv.providers_json, mv.commit_sha,
		        m.git_source, m.module_path
		 FROM module_versions mv
		 JOIN modules m ON m.id = mv.module_id
		 WHERE mv.id = $1`, moduleVersionID).
		Scan(&contractJSON, &providersJSON, &commitSHA, &gitSource, &modulePath)
	if err != nil {
		return codegen.CodegenInput{}, fmt.Errorf("resolver: module version %d: %w", moduleVersionID, err)
	}

	// Unmarshal contract.
	var contract registry.Contract
	if len(contractJSON) > 0 {
		if err := json.Unmarshal(contractJSON, &contract); err != nil {
			return codegen.CodegenInput{}, fmt.Errorf("resolver: unmarshal contract: %w", err)
		}
	}
	// Merge providers from providers_json (stored separately at registration).
	var providersData struct {
		RequiredCore      []string                    `json:"required_core"`
		RequiredProviders []registry.ContractProvider `json:"required_providers"`
	}
	if len(providersJSON) > 0 {
		_ = json.Unmarshal(providersJSON, &providersData)
	}
	contract.Providers = providersData.RequiredProviders
	contract.RequiredCore = providersData.RequiredCore

	// 3. state_backends → backend config (default row).
	var backendKind, backendBucket, backendRegion, backendEndpoint, backendLockTable string
	_ = r.pool.QueryRow(ctx,
		`SELECT kind, bucket, region, endpoint, lock_table FROM state_backends WHERE is_default = TRUE LIMIT 1`).
		Scan(&backendKind, &backendBucket, &backendRegion, &backendEndpoint, &backendLockTable)

	// 4. form values.
	var formValues map[string]any
	if len(req.FormValuesJson) > 0 {
		_ = json.Unmarshal(req.FormValuesJson, &formValues)
	}
	// 5. defaults.
	var defaults map[string]any
	if defaultsJSON != "" {
		_ = json.Unmarshal([]byte(defaultsJSON), &defaults)
	}

	// 6. path template (fallback per-layer when rule-set query is complex).
	pathTemplate := defaultPathTemplate(layerLogicalID)

	// 7. module source URL.
	moduleSource := buildModuleSource(gitSource, modulePath, commitSHA)

	// 8. slugify the component name (PathGenerator requires slug-safe names —
	// no spaces/uppercase). "ECS Instance" → "ecs-instance".
	componentSlug := slugify(componentName)

	// 8. W7-C: resolve cross-module dependencies → []codegen.DependencyRef.
	// Read module_dependencies for this module_version_id, then resolve each
	// to a DependencyRef with the upstream stack's state_key + remote_state var.
	deps := r.resolveDependencies(ctx, moduleVersionID, req.EnvID, req.TenantID, layerLogicalID, backendKind, backendBucket, backendRegion)

	return codegen.CodegenInput{
		Meta: pathgenerator.StackMeta{
			Layer:     layerLogicalID,
			Tenant:    req.TenantID,
			Space:     spaceSlug(req.SpaceID),
			Component: componentSlug,
			Env:       req.EnvID,
		},
		PathTemplate:  pathTemplate,
		Contract:      &contract,
		Defaults:      defaults,
		FormValues:    formValues,
		Cardinality:   cardinality,
		InstanceKey:   instanceKey,
		ModuleSource:  moduleSource,
		ComponentName: componentSlug,
		Backend: codegen.BackendConfig{
			Kind:      backendKind,
			Bucket:    backendBucket,
			Region:    backendRegion,
			Endpoint:  backendEndpoint,
			LockTable: backendLockTable,
		},
		Region:      backendRegion,
		Dependencies: deps,
	}, nil
}

// resolveDependencies reads module_dependencies for the given module_version_id
// and converts each to a codegen.DependencyRef. Each dep says "my var X needs
// upstream module Y's output Z" — we resolve the upstream stack's state_key
// (by layer + module + env + tenant) and build the DependencyRef that
// cross-layer.tf.tmpl renders as a terraform_remote_state block.
//
// MVP: when the upstream stack can't be found (no matching stack exists yet),
// the dep is skipped (treated as if the upstream doesn't exist). Phase 2 will
// surface required-missing deps as codegen errors.
func (r *Resolver) resolveDependencies(
	ctx context.Context,
	moduleVersionID int64,
	envID, tenantID, currentLayer string,
	backendKind, backendBucket, backendRegion string,
) []codegen.DependencyRef {
	// Read module_dependencies rows.
	rows, err := r.pool.Query(ctx,
		`SELECT variable_name, depends_on_layer, depends_on_module, output_key, required
		 FROM module_dependencies WHERE module_version_id = $1`, moduleVersionID)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var refs []codegen.DependencyRef
	for rows.Next() {
		var (
			varName, depLayer, depModule, outputKey string
			required                                bool
		)
		if err := rows.Scan(&varName, &depLayer, &depModule, &outputKey, &required); err != nil {
			continue
		}

		// MVP: derive the upstream state_key from a convention (layer/module/env).
		// The real lookup would JOIN stacks by (layer + module + env + tenant).
		// For MVP we use the path-template convention to synthesize a state_key.
		upstreamStateKey := defaultPathTemplate(depLayer)
		// Replace template vars with concrete values (rough MVP heuristic).
		upstreamStateKey = synthesizeStateKey(upstreamStateKey, depModule, envID, tenantID, depLayer)

		refs = append(refs, codegen.DependencyRef{
			Alias:    depModule, // data block alias = upstream module name
			StateKey: upstreamStateKey,
			Variables: map[string]string{
				varName: fmt.Sprintf("data.terraform_remote_state.%s.outputs.%s", depModule, outputKey),
			},
		})
	}
	return refs
}

// synthesizeStateKey renders a path template with concrete slugs for the
// upstream stack's state_key. MVP heuristic — Phase 2 replaces with a real
// stacks table lookup.
func synthesizeStateKey(template, component, env, tenant, layer string) string {
	out := template
	// text/template syntax {{.x}} → we do a crude string replace.
	replacements := map[string]string{
		"{{.component}}": component,
		"{{.env}}":       env,
		"{{.tenant}}":    tenant,
		"{{.layer}}":     layer,
		"{{.team}}":      "",     // unknown at resolve time for upstream
		"{{if .space}}{{.space}}/{{end}}": "", // strip space conditional
	}
	for k, v := range replacements {
		out = strings.ReplaceAll(out, k, v)
	}
	// Clean up double slashes from empty team.
	out = strings.ReplaceAll(out, "//", "/")
	return strings.Trim(out, "/")
}

// ResolvePlanCtx resolves the cloud account + region + provider prefix for
// credential injection into the terramate subprocess.
// W10: now matches the module's required_providers to the correct cloud_account
// provider, so a module requiring alicloud gets the alicloud account's creds.
func (r *Resolver) ResolvePlanCtx(ctx context.Context, req Request) (*terramate.PlanCtx, error) {
	// 1. Look up the module's required_providers to know which cloud we need.
	var providersJSON []byte
	_ = r.pool.QueryRow(ctx,
		`SELECT mv.providers_json
		 FROM catalog_items ci
		 JOIN module_versions mv ON mv.id = ci.module_version_id
		 WHERE ci.id = $1`, req.CatalogItemID).Scan(&providersJSON)

	// Parse required_providers to extract the provider source (e.g. "aliyun/alicloud").
	requiredProvider := ""
	if len(providersJSON) > 0 {
		var pd struct {
			RequiredProviders []struct {
				Source string `json:"source"`
			} `json:"required_providers"`
		}
		if json.Unmarshal(providersJSON, &pd) == nil && len(pd.RequiredProviders) > 0 {
			requiredProvider = pd.RequiredProviders[0].Source
		}
	}

	// 2. Map TF provider source → cloud_accounts.provider.
	// e.g. "aliyun/alicloud" → "aliyun", "hashicorp/aws" → "aws"
	cloudProviderFilter := ""
	if strings.Contains(requiredProvider, "alicloud") || strings.Contains(requiredProvider, "aliyun") {
		cloudProviderFilter = "aliyun"
	} else if strings.Contains(requiredProvider, "aws") {
		cloudProviderFilter = "aws"
	} else if strings.Contains(requiredProvider, "azurerm") || strings.Contains(requiredProvider, "azure") {
		cloudProviderFilter = "azure"
	} else if strings.Contains(requiredProvider, "google") || strings.Contains(requiredProvider, "gcp") {
		cloudProviderFilter = "gcp"
	}

	var (
		cloudAccountID int64
		region         string
		provider       string
		credID         *int64
	)
	// Query: authorized cloud account for this team, filtered by provider match.
	query := `SELECT ca.id, ca.default_region, ca.provider, ca.bootstrap_credential_id
		 FROM cloud_accounts ca
		 JOIN team_cloud_grants g ON g.cloud_account_id = ca.id
		 WHERE g.team_id = $1 AND g.enabled = TRUE
		   AND ca.status = 'active' AND ca.bootstrap_credential_id IS NOT NULL`
	args := []any{req.TeamID}
	if cloudProviderFilter != "" {
		query += ` AND ca.provider = $2`
		args = append(args, cloudProviderFilter)
	}
	query += ` ORDER BY ca.id LIMIT 1`

	err := r.pool.QueryRow(ctx, query, args...).Scan(&cloudAccountID, &region, &provider, &credID)
	if err != nil {
		if cloudProviderFilter != "" {
			return nil, fmt.Errorf("resolver: 团队 %d 无授权的 %s 云账号（模块需要 provider: %s），请在管理设置→云账号→团队授权 中配置", req.TeamID, cloudProviderFilter, requiredProvider)
		}
		return nil, fmt.Errorf("resolver: 团队 %d 无授权的云账号（请在管理设置→云账号→团队授权 中配置），错误: %w", req.TeamID, err)
	}
	if credID == nil {
		return nil, fmt.Errorf("resolver: cloud account %d has no bootstrap credential", cloudAccountID)
	}
	// Map provider → TF provider env prefix.
	prefix := "ALICLOUD"
	switch provider {
	case "aws":
		prefix = "AWS"
	case "azure":
		prefix = "ARM"
	case "gcp":
		prefix = "GOOGLE"
	}
	// The credential ID is the credentials.id (bootstrap_credential_id), NOT
	// the cloud_account.id. CredentialResolver.ResolveState reads this row.
	return &terramate.PlanCtx{
		CloudAccountID:    *credID, // credentials.id for ResolveState
		Region:            region,
		ProviderEnvPrefix: prefix,
	}, nil
}

// buildModuleSource constructs the Terraform module source URL.
func buildModuleSource(gitSource, modulePath, commitSHA string) string {
	if gitSource == "" {
		return ""
	}
	if modulePath == "" {
		return fmt.Sprintf("git::%s?ref=%s", gitSource, commitSHA)
	}
	return fmt.Sprintf("git::%s//%s?ref=%s", gitSource, modulePath, commitSHA)
}

// defaultPathTemplate returns a default path template per layer.
func defaultPathTemplate(layer string) string {
	switch layer {
	case "global":
		return "global/{{.component}}-{{.env}}"
	case "middleware":
		return "middleware/{{.component}}-{{.env}}"
	default:
		return "application/{{.team}}/{{.component}}-{{.env}}"
	}
}

// slugify converts a display name to a PathGenerator-safe slug: lowercase,
// spaces → hyphens, non-alphanumeric stripped. "ECS Instance" → "ecs-instance".
func slugify(name string) string {
	out := strings.ToLower(name)
	out = strings.ReplaceAll(out, " ", "-")
	var b strings.Builder
	for _, r := range out {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	result := b.String()
	if result == "" {
		return "component"
	}
	return result
}

// spaceSlug returns the space slug from a *int64 (MVP: empty — the space_id
// FK needs a JOIN to spaces.name; for MVP we leave it empty and the path
// template handles missing space gracefully).
func spaceSlug(id *int64) string {
	return ""
}

// Ensure generated.Request is aliased (Request is already defined in pipeline.go
// as type Request = generated.Request, so no action needed here).
var _ generated.Request // keep import for documentation
