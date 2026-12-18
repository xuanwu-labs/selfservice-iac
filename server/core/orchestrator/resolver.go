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
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xuanwu-labs/selfservice-iac/server/core/codegen"
	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
	"github.com/xuanwu-labs/selfservice-iac/server/core/stackmodel/pathgenerator"
	"github.com/xuanwu-labs/selfservice-iac/server/core/terramate"
)

// Resolver is the concrete CodegenInputResolver + PlanCtxResolver. It wraps a
// pool for the JOIN queries and is safe for concurrent use.
type Resolver struct {
	pool *pgxpool.Pool
	// box seals/opens request sensitive variables (D51). Optional until
	// wired — SetSecretBox is called from wire_gen; a sealed value met with
	// a nil box fails loudly instead of leaking.
	box *secrets.Box
}

// SetSecretBox wires the sealed-box collaborator used by ResolvePlanCtx to
// unseal the request's sensitive variables (called from wire_gen).
func (r *Resolver) SetSecretBox(b *secrets.Box) {
	r.box = b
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
		instancesJSON, defaultTagsJSON            []byte
	)
	err := r.pool.QueryRow(ctx,
		`SELECT module_version_id, defaults_json, cardinality, layer_logical_id,
		        instance_key, display_name, per_instance_fields_json, default_tags_json
		 FROM catalog_items WHERE id = $1`, req.CatalogItemID).
		Scan(&moduleVersionID, &defaultsJSON, &cardinality, &layerLogicalID,
			&instanceKey, &componentName, &instancesJSON, &defaultTagsJSON)
	if err != nil {
		return codegen.CodegenInput{}, fmt.Errorf("resolver: catalog item %d: %w", req.CatalogItemID, err)
	}

	// 2. module_versions + modules → contract, providers, commit, source.
	var (
		contractJSON, providersJSON      []byte
		commitSHA, gitSource, modulePath string
	)
	err = r.pool.QueryRow(ctx,
		`SELECT mv.variables_contract_json, mv.required_providers_json, mv.commit_sha,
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
	// Merge providers from required_providers_json (stored separately at registration).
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
	var backendEncrypt bool
	_ = r.pool.QueryRow(ctx,
		`SELECT kind, bucket, region, endpoint, lock_table, encrypt FROM state_backends WHERE is_default = TRUE LIMIT 1`).
		Scan(&backendKind, &backendBucket, &backendRegion, &backendEndpoint, &backendLockTable, &backendEncrypt)
	// Self-hosted S3 (MinIO) cannot do SSE without KMS — force encrypt=false
	// or state save 501s AFTER resources are created.
	if backendEndpoint != "" {
		backendEncrypt = false
	}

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

	// 6. path template — D24: the AUTHORITY is the active layer rule set in
	// the DB (layer_rule_set_versions.layers_json); the hardcoded
	// LayerPathTemplate is only the fallback when no rule set is seeded.
	// W13 B10: previously the hardcoded template was used unconditionally,
	// silently dropping the {{.tenant}} segment the seed configures — two
	// tenants requesting the same component+env collided on one state key.
	pathTemplate := r.dbPathTemplate(ctx, layerLogicalID)

	// 7. module source URL.
	moduleSource := buildModuleSource(gitSource, modulePath, commitSHA)

	// 8. slugify the component name (PathGenerator requires slug-safe names —
	// no spaces/uppercase). "ECS Instance" → "ecs-instance".
	componentSlug := pathgenerator.Slugify(componentName)

	// W12 P0 fix: the provider block's region comes from the CLOUD ACCOUNT
	// (via the module's required provider + team grant), NOT the state backend
	// — backend.region is a fake value for self-hosted S3 (MinIO "us-east-1")
	// and hardcoding it in `provider "alicloud" { region = ... }` created
	// resources in the WRONG cloud region (explicit config overrides the
	// ALICLOUD_REGION env the runner injects).
	cloudRegion := r.cloudAccountRegion(ctx, providersJSON, req.TeamID)

	// 8. W7-C: resolve cross-module dependencies → []codegen.DependencyRef.
	// Read module_dependencies for this module_version_id, then resolve each
	// to a DependencyRef with the upstream stack's state_key + remote_state var.
	deps, depErr := r.resolveDependencies(ctx, moduleVersionID, req)
	if depErr != nil {
		return codegen.CodegenInput{}, fmt.Errorf("resolver: %w", depErr)
	}

	// W12 P1-d: resolve team slug from teams table for the application-layer
	// path template (application/{{.team}}/...). Previously was empty →
	// repo_path "application//ecs-dev" with double slash.
	teamSlug := ""
	if req.TeamID > 0 {
		_ = r.pool.QueryRow(ctx,
			`SELECT slug FROM teams WHERE id = $1`, req.TeamID).Scan(&teamSlug)
	}

	return codegen.CodegenInput{
		Meta: pathgenerator.StackMeta{
			Layer:     layerLogicalID,
			Tenant:    orDefault(req.TenantID, "platform-default"),
			Team:      teamSlug,
			Space:     spaceSlug(req.SpaceID),
			Component: componentSlug,
			Env:       req.EnvID,
		},
		PathTemplate:  pathTemplate,
		Contract:      &contract,
		Defaults:      defaults,
		FormValues:    formValues,
		Governance:    governanceFromJSON(defaultTagsJSON, &contract),
		Cardinality:   cardinality,
		InstanceKey:   instanceKey,
		Instances:     instancesFromForm(cardinality, formValues),
		ModuleSource:  moduleSource,
		ComponentName: componentSlug,
		Backend: codegen.BackendConfig{
			Kind:      backendKind,
			Bucket:    backendBucket,
			Region:    backendRegion,
			Endpoint:  backendEndpoint,
			LockTable: backendLockTable,
			Encrypt:   backendEncrypt,
		},
		Region:       cloudRegion,
		Dependencies: deps,
	}, nil
}

// resolveDependencies reads module_dependencies for the given module_version_id
// and resolves each to a codegen.DependencyRef by querying the REAL stacks table
// (Spacelift-style: stack-to-stack DAG dependencies via terraform_remote_state).
//
// Resolution priority per dependency:
//  1. User-selected stack ID (from request's selected_upstream_stacks map)
//  2. Auto-select if exactly one matching stack exists in stacks table
//  3. If required + zero candidates → error (blocked: "请先申请 VPC")
//  4. If not required + zero candidates → silently skip
func (r *Resolver) resolveDependencies(
	ctx context.Context,
	moduleVersionID int64,
	req Request,
) ([]codegen.DependencyRef, error) {
	// Contract variable types — needed to adapt the injected expression when
	// a LIST variable (e.g. ECS security_group_ids) binds to a SCALAR upstream
	// output (security_group_id): the expression must be wrapped in [ ... ].
	varTypes := map[string]string{}
	var contractJSON []byte
	if err := r.pool.QueryRow(ctx,
		`SELECT variables_contract_json FROM module_versions WHERE id = $1`, moduleVersionID).
		Scan(&contractJSON); err == nil && len(contractJSON) > 0 {
		var c struct {
			Variables []struct {
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"variables"`
		}
		if json.Unmarshal(contractJSON, &c) == nil {
			for _, v := range c.Variables {
				varTypes[v.Name] = v.Type
			}
		}
	}

	// Read module_dependencies rows.
	rows, err := r.pool.Query(ctx,
		`SELECT variable_name, depends_on_layer, depends_on_module, output_key, required
		 FROM module_dependencies WHERE module_version_id = $1`, moduleVersionID)
	if err != nil {
		return nil, nil // best-effort; deps are optional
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

		var stateKey string

		// 1. Check if user selected a specific upstream stack for this variable.
		// selected_upstream_stacks is stored in form_values_json as a nested map
		// or we read it from requests if we add a column. For MVP, we check
		// form_values_json for a key matching "__upstream_<varName>".
		if len(req.FormValuesJson) > 0 {
			var fv map[string]any
			if json.Unmarshal(req.FormValuesJson, &fv) == nil {
				if sel, ok := fv["__upstream_"+varName].(string); ok && sel != "" {
					// User selected this stack ID — look up its state_key.
					_ = r.pool.QueryRow(ctx,
						`SELECT state_key FROM stacks WHERE id = $1`, sel).Scan(&stateKey)
				}
			}
		}

		// 2. If no user selection, query stacks table for matching upstream.
		if stateKey == "" {
			stackRows, qErr := r.pool.Query(ctx,
				`SELECT state_key FROM stacks
				 WHERE layer = $1 AND component LIKE $2 AND env = $3
				 ORDER BY updated_at DESC`, depLayer, "%"+depModule+"%", req.EnvID)
			if qErr == nil {
				var candidates []string
				for stackRows.Next() {
					var sk string
					if err := stackRows.Scan(&sk); err != nil {
						continue
					}
					candidates = append(candidates, sk)
				}
				stackRows.Close()

				switch len(candidates) {
				case 0:
					if required {
						return nil, fmt.Errorf(
							"resolver: 该资源依赖 %s/%s（环境 %s），但尚未部署。请先申请上游资源",
							depLayer, depModule, req.EnvID)
					}
					// Not required — silently skip this dependency.
					continue
				case 1:
					stateKey = candidates[0]
				default:
					// Multiple candidates — auto-select the most recent (first in DESC order).
					stateKey = candidates[0]
				}
			}
		}

		if stateKey == "" {
			continue
		}

		// Lowercase the stateKey for the after path — RecordStack may store
		// display-name casing ("VPC") but PathGenerator slugifies to "vpc".
		// Terramate's after attribute is case-sensitive on directory names.
		afterPath := strings.ToLower(stateKey)

		// Build the injection expression. A scalar output bound to a list
		// variable is wrapped as a single-element list so terraform type
		// checking passes (e.g. security_group_ids = [remote_state...id]).
		expr := fmt.Sprintf("data.terraform_remote_state.%s.outputs.%s", depModule, outputKey)
		if t, ok := varTypes[varName]; ok && strings.HasPrefix(t, "list") &&
			!strings.HasPrefix(t, "list(list") {
			expr = "[" + expr + "]"
		}

		refs = append(refs, codegen.DependencyRef{
			Alias:    depModule,
			StateKey: stateKey,
			Variables: map[string]string{
				varName: expr,
			},
		})
		_ = afterPath
	}
	return refs, nil
}

// ResolvePlanCtx resolves the cloud account + region + provider prefix for
// credential injection into the terramate subprocess.
// W10: now matches the module's required_providers to the correct cloud_account
// provider, so a module requiring alicloud gets the alicloud account's creds.
func (r *Resolver) ResolvePlanCtx(ctx context.Context, req Request) (*terramate.PlanCtx, error) {
	// 1. Look up the module's required_providers (cloud selection) and the
	// variables contract (which variables are sensitive — D51 unsealing).
	var providersJSON, contractJSON []byte
	err := r.pool.QueryRow(ctx,
		`SELECT mv.required_providers_json, mv.variables_contract_json
		 FROM catalog_items ci
		 JOIN module_versions mv ON mv.id = ci.module_version_id
		 WHERE ci.id = $1`, req.CatalogItemID).Scan(&providersJSON, &contractJSON)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Missing catalog item: tolerated here — the cloud-account lookup
			// below surfaces the friendly operator error (historical behavior).
			providersJSON, contractJSON = nil, nil
		} else {
			return nil, fmt.Errorf("resolver: catalog item %d contract lookup: %w", req.CatalogItemID, err)
		}
	}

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

	err = r.pool.QueryRow(ctx, query, args...).Scan(&cloudAccountID, &region, &provider, &credID)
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
	// W12 P0-3: also resolve the state backend's credential for terraform init.
	var stateBackendCredID int64
	_ = r.pool.QueryRow(ctx,
		`SELECT credential_id FROM state_backends WHERE is_default = TRUE LIMIT 1`).
		Scan(&stateBackendCredID)

	// D51: unseal the request's sensitive variables into PlanCtx.SecretVars.
	// Only secbox:v1:* values are ciphertext; the migration placeholder and
	// legacy plaintext are skipped (nothing to inject).
	var contract registry.Contract
	if len(contractJSON) > 0 {
		if err := json.Unmarshal(contractJSON, &contract); err != nil {
			return nil, fmt.Errorf("resolver: unmarshal contract: %w", err)
		}
	}
	var formValues map[string]any
	if len(req.FormValuesJson) > 0 {
		_ = json.Unmarshal(req.FormValuesJson, &formValues)
	}
	secretVars, err := unsealSecretVars(&contract, formValues, r.box)
	if err != nil {
		return nil, err
	}

	return &terramate.PlanCtx{
		CloudAccountID:           *credID,
		Region:                   region,
		ProviderEnvPrefix:        prefix,
		StateBackendCredentialID: stateBackendCredID,
		SecretVars:               secretVars,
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

// slugify/layerPathTemplate moved to pathgenerator (Slugify/LayerPathTemplate)
// so RecordStack and codegen share ONE implementation — duplicated logic
// produced diverging paths ("global/VPC-dev" vs "global/vpc-dev").

// spaceSlug returns the space slug from a *int64 (MVP: empty — the space_id// FK needs a JOIN to spaces.name; for MVP we leave it empty and the path
// template handles missing space gracefully).
func spaceSlug(id *int64) string {
	return ""
}
func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// cloudAccountRegion resolves the cloud region for the generated provider
// block: the team's granted cloud account matching the module's required
// provider. Empty when nothing matches — the template then omits `region`
// and the runner-injected env var (<prefix>_REGION) drives the provider.
func (r *Resolver) cloudAccountRegion(ctx context.Context, providersJSON []byte, teamID int64) string {
	filter := providerFilterFromSources(providersJSON)
	query := `SELECT ca.default_region
		 FROM cloud_accounts ca
		 JOIN team_cloud_grants g ON g.cloud_account_id = ca.id
		 WHERE g.team_id = $1 AND g.enabled = TRUE
		   AND ca.status = 'active' AND ca.default_region <> ''`
	args := []any{teamID}
	if filter != "" {
		query += ` AND ca.provider = $2`
		args = append(args, filter)
	}
	query += ` ORDER BY ca.id LIMIT 1`
	var region string
	_ = r.pool.QueryRow(ctx, query, args...).Scan(&region)
	return region
}

// providerFilterFromSources maps required_providers sources to the
// cloud_accounts.provider enum (proto CloudProvider). Mirrors ResolvePlanCtx.
func providerFilterFromSources(providersJSON []byte) string {
	var pd struct {
		RequiredProviders []struct {
			Source string `json:"source"`
		} `json:"required_providers"`
	}
	if json.Unmarshal(providersJSON, &pd) != nil || len(pd.RequiredProviders) == 0 {
		return ""
	}
	switch src := pd.RequiredProviders[0].Source; {
	case strings.Contains(src, "alicloud") || strings.Contains(src, "aliyun"):
		return "aliyun"
	case strings.Contains(src, "aws"):
		return "aws"
	case strings.Contains(src, "azurerm") || strings.Contains(src, "azure"):
		return "azure"
	case strings.Contains(src, "google") || strings.Contains(src, "gcp"):
		return "gcp"
	default:
		return ""
	}
}

// instancesFromForm extracts the per-instance rows for MAP cardinality
// (D25): the form carries an "instances" array, each element a map of the
// per-instance fields (the for_each key field among them). Returns nil for
// single cardinality — the generator renders a plain module block then.
func instancesFromForm(cardinality string, formValues map[string]any) []map[string]any {
	if cardinality != "map" || formValues == nil {
		return nil
	}
	raw, ok := formValues["instances"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// governanceTags builds the S9 platform-mandated Governance map (D28 L1/L6):
// the catalog item's default_tags_json plus the immutable managed-by marker.
// The `tags` key is injected ONLY when the module's contract declares a
// `tags` variable — blindly injecting it would render an unsupported
// argument for modules without one.
func governanceTags(defaultTags map[string]string, contract *registry.Contract) map[string]any {
	if contract == nil {
		return nil
	}
	declaresTags := false
	for _, v := range contract.Variables {
		if v.Name == "tags" {
			declaresTags = true
			break
		}
	}
	if !declaresTags {
		return nil
	}
	merged := make(map[string]any, len(defaultTags)+1)
	for k, v := range defaultTags {
		merged[k] = v
	}
	merged["managed-by"] = "aether-platform"
	return map[string]any{"tags": merged}
}

// governanceFromJSON unmarshals default_tags_json and derives the S9
// Governance map (see governanceTags).
func governanceFromJSON(defaultTagsJSON []byte, contract *registry.Contract) map[string]any {
	if len(defaultTagsJSON) == 0 {
		return nil
	}
	var tags map[string]string
	if json.Unmarshal(defaultTagsJSON, &tags) != nil || len(tags) == 0 {
		return nil
	}
	return governanceTags(tags, contract)
}

// dbPathTemplate reads the active default layer rule set and returns the
// path_template for the layer; empty (→ caller falls back) on any miss.
func (r *Resolver) dbPathTemplate(ctx context.Context, layerLogicalID string) string {
	var layersJSON []byte
	if err := r.pool.QueryRow(ctx,
		`SELECT layers_json FROM layer_rule_set_versions
		 WHERE status = 'active' AND is_default = TRUE
		 ORDER BY version_id DESC LIMIT 1`).Scan(&layersJSON); err != nil {
		return ""
	}
	return pathgenerator.ParseLayersJSON(layersJSON)[layerLogicalID]
}
