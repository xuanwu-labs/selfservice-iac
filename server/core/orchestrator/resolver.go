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
		        instance_key, COALESCE(component_name, name), instances_json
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
	var backendKind, backendBucket, backendRegion string
	_ = r.pool.QueryRow(ctx,
		`SELECT kind, bucket, region FROM state_backends WHERE is_default = TRUE LIMIT 1`).
		Scan(&backendKind, &backendBucket, &backendRegion)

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

	return codegen.CodegenInput{
		Meta: pathgenerator.StackMeta{
			Layer:     layerLogicalID,
			Tenant:    req.TenantID,
			Space:     spaceSlug(req.SpaceID),
			Component: componentName,
			Env:       req.EnvID,
		},
		PathTemplate:  pathTemplate,
		Contract:      &contract,
		Defaults:      defaults,
		FormValues:    formValues,
		Cardinality:   cardinality,
		InstanceKey:   instanceKey,
		ModuleSource:  moduleSource,
		ComponentName: componentName,
		Backend: codegen.BackendConfig{
			Kind:   backendKind,
			Bucket: backendBucket,
			Region: backendRegion,
		},
		Region: backendRegion,
	}, nil
}

// ResolvePlanCtx resolves the cloud account + region + provider prefix for
// credential injection into the terramate subprocess.
// MVP: uses the first active cloud_account with a bootstrap credential.
func (r *Resolver) ResolvePlanCtx(ctx context.Context, req Request) (*terramate.PlanCtx, error) {
	var (
		cloudAccountID int64
		region         string
		provider       string
		credID         *int64
	)
	err := r.pool.QueryRow(ctx,
		`SELECT id, default_region, provider, bootstrap_credential_id
		 FROM cloud_accounts
		 WHERE status = 'active' AND bootstrap_credential_id IS NOT NULL
		 ORDER BY id LIMIT 1`).Scan(&cloudAccountID, &region, &provider, &credID)
	if err != nil {
		return nil, fmt.Errorf("resolver: no bootstrapped cloud account: %w", err)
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

// spaceSlug returns the space slug from a *int64 (MVP: empty — the space_id
// FK needs a JOIN to spaces.name; for MVP we leave it empty and the path
// template handles missing space gracefully).
func spaceSlug(id *int64) string {
	return ""
}

// Ensure generated.Request is aliased (Request is already defined in pipeline.go
// as type Request = generated.Request, so no action needed here).
var _ generated.Request // keep import for documentation
