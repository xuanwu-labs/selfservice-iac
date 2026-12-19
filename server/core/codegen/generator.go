// Package codegen implements the W2 MVP code generation engine. It is the
// single pipeline that converts a CodegenInput (form values + module contract
// + catalog defaults + cross-layer dependencies) into a Terraform/Terramate
// file tree, returned as an in-memory FileSet.
//
// generator.go is the orchestration entry point. It:
//  1. Calls PathGenerator (D29) to derive the stack identity quadruple
//     (repo_path / state_key / stack_id / terramate_tags). codegen MUST NOT
//     string-concatenate paths itself.
//  2. Runs the 5-stage parameter pipeline (pipeline.go, design D3) to produce
//     resolved variable values.
//  3. Renders each .tf / .hcl file from an embedded text/template.
//  4. Returns a FileSet (map[string][]byte) keyed by repo_path/filename.
//
// Determinism (design D19): the same CodegenInput always produces the same
// FileSet. There is no time.Now(), no RNG, no non-deterministic ordering:
// text/template ranges over maps in sorted-key order, slice order is preserved
// from the input, and FileSet keys use forward slashes (path.Join) on every OS.
package codegen

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"text/template"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/core/stackmodel/pathgenerator"
)

// templateFS holds the embedded .tmpl files. Templates are the single source
// of truth for HCL structure (design D2) and are NOT user-configurable in MVP.
//
//go:embed templates/*.tmpl
var templateFS embed.FS

// funcMap is the shared template FuncMap. renderHCL is the only custom
// function; it turns a Go value into HCL attribute syntax (see hcl.go).
var funcMap = template.FuncMap{
	"renderHCL":        renderHCLValue,
	"joinRequiredCore": joinSpace, // ["~> 1.0", ">= 1.0.0"] → "~> 1.0 >= 1.0.0"
	"joinConstraints":  joinSpace, // same helper, version constraints are space-joined
	"tagSafe":          tagSafe,   // "layer:global" → "layer/global" (terramate tag charset: [a-z0-9._-/])
}

// tagSafe converts an internal tag like "layer:global" to terramate's valid
// charset. Terramate tags only allow [a-z0-9._-/] — colons are rejected.
// We use "/" as the key-value separator: "layer:global" → "layer/global".
func tagSafe(tag string) string {
	return strings.ReplaceAll(tag, ":", "/")
}

// joinSpace joins a []string with single spaces. Used by versions.tf.tmpl to
// render version-constraint slices (e.g. ["1.280.0"] → "1.280.0"; ["~> 1.0",
// ">= 1.0.0"] → "~> 1.0 >= 1.0.0"). Returns "" for nil/empty so the template's
// {{if .Constraints}} guard still works.
func joinSpace(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " "
		}
		out += p
	}
	return out
}

// tmplCache caches parsed templates by filename. Parsing is deterministic and
// the embedded bytes never change, so caching is safe across goroutines.
var tmplCache sync.Map // map[string]*template.Template

// BackendConfig describes the Terraform remote state backend. It is read from
// the state_backends table by the orchestrator (doc 09 §6, design D6) — codegen
// never hardcodes a bucket name.
type BackendConfig struct {
	Kind      string // "s3" | "oss" | "cos" | "local"
	Bucket    string // state_backends.bucket
	Region    string // state_backends.region
	Endpoint  string // state_backends.endpoint (MinIO/OSS custom endpoint)
	LockTable string // state_backends.lock_table (DynamoDB / TableStore)
	// Encrypt controls backend-side encryption. MUST be false for self-hosted
	// S3 (MinIO): SSE without a configured KMS makes PutObject return 501
	// NotImplemented — which only surfaces at apply time (state save), after
	// the cloud resources are already created.
	Encrypt bool // state_backends.encrypt
}

// DependencyRef is one cross-layer upstream dependency. Variables maps a
// contract variable name to the HCL expression that reads it from the upstream
// stack's remote_state (e.g. {"vpc_id": "data.terraform_remote_state.vpc.outputs.vpc_id"}).
type DependencyRef struct {
	Alias     string            // data block alias, also used as the module var binding target name
	StateKey  string            // upstream stack's state_key (PathGenerator output)
	Variables map[string]string // {contract_var: "data.terraform_remote_state.<alias>.outputs.<out>"}
}

// CodegenInput is everything Generate needs. The orchestrator (W2 task) is
// responsible for resolving DB rows into these Go-native fields before calling
// Generate; codegen performs no DB access.
type CodegenInput struct {
	Meta          pathgenerator.StackMeta // layer/tenant/team/space/component/env slugs
	PathTemplate  string                  // from layer_rule_set_versions.layers_json
	Contract      *registry.Contract      // module_versions.variables_contract_json
	Defaults      map[string]any          // catalog_items.defaults_json
	Governance    map[string]any          // platform-forced vars (tags/state_key-as-var); highest priority
	FormValues    map[string]any          // form_values_json (user input)
	Cardinality   string                  // "single" (default) | "map"
	Instances     []map[string]any        // map cardinality: [{name:"web",...},...]
	InstanceKey   string                  // map cardinality: key field name in each instance
	ModuleSource  string                  // pre-built: "git::ssh://...//atomic/ecs?ref=abc123"
	ModuleVersion string                  // "" for git, "1.0.0" for registry
	Backend       BackendConfig           // remote state backend
	Dependencies  []DependencyRef         // cross-layer upstream refs
	ComponentName string                  // module block name, e.g. "rds" | "ecs"
	// Region is the cloud region for the root provider block (e.g. "cn-hangzhou"
	// for alicloud). Credentials are NEVER rendered — they come from env at
	// runtime. Empty = no region in the provider block (env-driven).
	Region string
}

// FileSet is the generator's output: repo-relative path → file content.
// Persistence (git add/commit) is the workspace manager's job (design D1) —
// codegen never touches the filesystem, which makes output trivially testable
// via golden-file comparison.
type FileSet map[string][]byte

// secretPlaceholder is the fixed placeholder written into the provenance
// snapshot (requests.resolved_params_json) for values of sensitive contract
// variables (D51): the audit trail shows THAT a value was provided, never
// WHAT it was.
const secretPlaceholder = "<secret>"

// maskSensitive returns a shallow copy of m in which the values of sensitive
// contract variables are replaced by secretPlaceholder. The input map is not
// mutated (the resolved_params_json builder still needs the raw inputs).
// Only string-ish values matter, but any value type at a sensitive key is
// masked — the key alone decides.
func maskSensitive(m map[string]any, contract *registry.Contract) map[string]any {
	sensitive := sensitiveNames(contract)
	if m == nil || len(sensitive) == 0 {
		return m
	}
	keys := make(map[string]struct{}, len(sensitive))
	for _, n := range sensitive {
		keys[n] = struct{}{}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if _, ok := keys[k]; ok {
			out[k] = secretPlaceholder
			continue
		}
		out[k] = v
	}
	return out
}

// provenanceSnapshot returns the auditable input layers of a codegen run
// (D28: requests.resolved_params_json). It captures WHAT fed the generation —
// the per-stage sources — without dumping the entire contract. Values of
// sensitive contract variables are recorded as secretPlaceholder (D51).
func (in CodegenInput) ProvenanceSnapshot() map[string]any {
	deps := make([]map[string]string, 0, len(in.Dependencies))
	for _, d := range in.Dependencies {
		deps = append(deps, map[string]string{
			"alias": d.Alias, "state_key": d.StateKey,
		})
	}
	return map[string]any{
		"component":    in.ComponentName,
		"cardinality":  in.Cardinality,
		"defaults":     maskSensitive(in.Defaults, in.Contract),
		"form_values":  maskSensitive(in.FormValues, in.Contract),
		"governance":   maskSensitive(in.Governance, in.Contract),
		"dependencies": deps,
	}
}

// Generator is the codegen entry point. It holds the PathGenerator (the only
// collaborator) and is otherwise stateless and safe for concurrent use.
type Generator struct {
	pg *pathgenerator.PathGenerator
}

// NewGenerator returns a Generator bound to the given PathGenerator.
func NewGenerator(pg *pathgenerator.PathGenerator) *Generator {
	return &Generator{pg: pg}
}

// Generate produces the full file tree for one stack (design D1 incremental:
// one catalog item → one stack directory, never a global re-generate).
//
// The ctx is accepted for future cancellation hooks; current MVP work is pure
// CPU and does not block, but the signature is stable so the orchestrator can
// wire cancellation without a later API break.
func (g *Generator) Generate(ctx context.Context, in CodegenInput) (FileSet, error) {
	// Honour cancellation even though rendering is fast; cheap to check and
	// keeps the contract honest.
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("codegen: cancelled before generation: %w", ctx.Err())
	default:
	}

	// Stage 1 — path identity. PathGenerator is the sole authority for
	// repo_path/state_key/stack_id/tags (D24/D29). codegen must not concat.
	pr, err := g.pg.Generate(in.Meta, in.PathTemplate)
	if err != nil {
		return nil, fmt.Errorf("codegen: path generation: %w", err)
	}

	// Stage 2 — parameter pipeline (design D3). Governance always wins.
	// P0-1 fix: state_key is platform metadata for backend.tf ONLY.
	// It MUST NOT be injected into module args (would cause "Unsupported
	// argument" in terraform plan for standard modules). Governance vars
	// from caller (tags, etc.) are still applied.
	resolved := ResolveParams(in.Contract, in.Defaults, in.FormValues, in.Governance, in.Dependencies)

	// Remove state_key from resolved if it leaked in (defensive — it shouldn't
	// be there unless a module literally declares a variable named state_key,
	// which is extremely rare and would be wrong for standard modules).
	delete(resolved, "state_key")

	// W12 P1-a: strip __upstream_* keys — they're internal stack-selection
	// metadata (used by resolver for dependency resolution), NOT module args.
	// Without this, main.tf renders `__upstream_vswitch_id = "..."` → terraform
	// plan errors with "Unsupported argument".
	for k := range resolved {
		if strings.HasPrefix(k, "__upstream_") {
			delete(resolved, k)
		}
	}

	// P0-3 fix: for map cardinality, split resolved vars into per-instance
	// (from Instances' keys, bound via each.value.X) and shared (rest of
	// resolved, rendered directly). For single cardinality, all vars are shared.
	perInstanceFields := []string{}
	sharedVars := make(map[string]any, len(resolved))
	if in.Cardinality == "map" && len(in.Instances) > 0 {
		// Collect field names from the first instance (excluding InstanceKey).
		for k := range in.Instances[0] {
			if k != in.InstanceKey {
				perInstanceFields = append(perInstanceFields, k)
			}
		}
		sort.Strings(perInstanceFields) // deterministic (D19)
		// Shared vars = resolved minus per-instance fields.
		piSet := make(map[string]bool, len(perInstanceFields))
		for _, f := range perInstanceFields {
			piSet[f] = true
		}
		for k, v := range resolved {
			if !piSet[k] {
				sharedVars[k] = v
			}
		}
	} else {
		sharedVars = resolved
	}

	// Sensitive vars (D51). The contract's sensitive flag is the ONLY input:
	// a sensitive variable never renders as a literal (user-filled value OR
	// default), regardless of which pipeline stage supplied it. The module
	// argument is rewired to var.<name> and the stack root module declares
	// variable "<name>" (variables.tf).
	sensitiveVars := sensitiveNames(in.Contract)

	// Map cardinality + per-instance sensitive field is not supported (D51
	// "不做"): for_each instances are per-instance differentiated, so a secret
	// would have to differ per instance while TF_VAR_<name> (step 2 wiring)
	// injects ONE value for the whole stack. Fail loudly, produce no files.
	if in.Cardinality == "map" && len(in.Instances) > 0 && len(sensitiveVars) > 0 {
		sensitive := make(map[string]struct{}, len(sensitiveVars))
		for _, n := range sensitiveVars {
			sensitive[n] = struct{}{}
		}
		for i, inst := range in.Instances {
			for k := range inst {
				if _, ok := sensitive[k]; ok {
					return nil, fmt.Errorf(
						"codegen: per-instance sensitive field %q (instance #%d) is not supported: "+
							"sensitive variables must be stack-shared", k, i)
				}
			}
		}
	}

	// Strip sensitive names from the literal-rendered set: the shared loop
	// must not see them even when a value exists (defaults included).
	for _, n := range sensitiveVars {
		delete(sharedVars, n)
	}

	files := make(FileSet, 5)

	// Stage 3 — render. Each file is added to the FileSet under
	// repo_path/filename. path.Join guarantees POSIX separators on every OS,
	// so the same input yields identical keys on Linux and Windows (D19).
	if err := addFile(files, pr.RepoPath, "main.tf", map[string]any{
		"ComponentName":     in.ComponentName,
		"ModuleSource":      in.ModuleSource,
		"ModuleVersion":     in.ModuleVersion,
		"Cardinality":       in.Cardinality,
		"Instances":         in.Instances,
		"InstanceKey":       in.InstanceKey,
		"PerInstanceFields": perInstanceFields,
		"SharedVars":        sharedVars,
		"SensitiveVars":     sensitiveVars,
	}); err != nil {
		return nil, fmt.Errorf("codegen: render main.tf: %w", err)
	}

	// versions.tf — auto-rendered from the module's required_providers (the
	// "auto-adapt" the operator asked for). required_providers is extracted at
	// registration via terraform-config-inspect and carried in Contract.Providers.
	// The module itself MUST NOT ship versions.tf (would conflict). Credentials
	// are NEVER rendered here — injected via env at runtime.
	if in.Contract != nil && (len(in.Contract.Providers) > 0 || len(in.Contract.RequiredCore) > 0) {
		if err := addFile(files, pr.RepoPath, "versions.tf", map[string]any{
			"Providers":    in.Contract.Providers,
			"RequiredCore": in.Contract.RequiredCore,
			"Region":       in.Region,
		}); err != nil {
			return nil, fmt.Errorf("codegen: render versions.tf: %w", err)
		}
	}

	if err := addFile(files, pr.RepoPath, "backend.tf", map[string]any{
		"Backend":  in.Backend,
		"StateKey": pr.StateKey,
	}); err != nil {
		return nil, fmt.Errorf("codegen: render backend.tf: %w", err)
	}

	if err := addFile(files, pr.RepoPath, "stack.tm.hcl", map[string]any{
		"StackID": pr.StackID,
		"Tags":    pr.TerramateTags,
		"After":   afterPaths(in.Dependencies),
	}); err != nil {
		return nil, fmt.Errorf("codegen: render stack.tm.hcl: %w", err)
	}

	// variables.tf — root-module variable declarations for the contract's
	// sensitive variables (D51 敏感变量只留声明). Rendered ONLY when at least
	// one sensitive variable exists, so contracts without them keep the exact
	// previous output (no empty-file git noise).
	if len(sensitiveVars) > 0 {
		decls, err := sensitiveVarDecls(in.Contract)
		if err != nil {
			return nil, fmt.Errorf("codegen: variables.tf: %w", err)
		}
		if err := addFile(files, pr.RepoPath, "variables.tf", map[string]any{
			"Variables": decls,
		}); err != nil {
			return nil, fmt.Errorf("codegen: render variables.tf: %w", err)
		}
	}

	// outputs.tf only when the contract declares outputs (design: avoid an
	// empty file that would add git-diff noise).
	if in.Contract != nil && len(in.Contract.Outputs) > 0 {
		if err := addFile(files, pr.RepoPath, "outputs.tf", map[string]any{
			"Outputs":       in.Contract.Outputs,
			"Cardinality":   in.Cardinality,
			"ComponentName": in.ComponentName,
		}); err != nil {
			return nil, fmt.Errorf("codegen: render outputs.tf: %w", err)
		}
	}

	// cross-layer.tf only when there is at least one upstream dependency.
	if len(in.Dependencies) > 0 {
		if err := addFile(files, pr.RepoPath, "cross-layer.tf", map[string]any{
			"Dependencies": in.Dependencies,
			"Backend":      in.Backend,
		}); err != nil {
			return nil, fmt.Errorf("codegen: render cross-layer.tf: %w", err)
		}
	}

	return files, nil
}

// addFile renders a single template into the FileSet at repoPath/filename.
// It centralizes template lookup + execution so each file only differs by its
// data payload, not by boilerplate.
func addFile(files FileSet, repoPath, filename string, data any) error {
	content, err := renderTemplate(filename, data)
	if err != nil {
		return err
	}
	files[path.Join(repoPath, filename)] = content
	return nil
}

// renderTemplate parses (and caches) the named embedded template and executes
// it against data. All templates use Option("missingkey=error") so a typo'd
// template key is a hard error instead of silently rendering empty (W1-04 P1-4).
func renderTemplate(filename string, data any) ([]byte, error) {
	tmpl, err := getTemplate(filename)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("execute %s: %w", filename, err)
	}
	return buf.Bytes(), nil
}

// getTemplate returns a cached parsed template for filename, parsing it on
// first use. Parsing reads from the embedded FS, applies the shared FuncMap
// (renderHCL) and the missingkey=error option.
func getTemplate(filename string) (*template.Template, error) {
	if v, ok := tmplCache.Load(filename); ok {
		return v.(*template.Template), nil
	}
	// Embedded template files live under templates/<filename>.tmpl; the .tmpl
	// suffix keeps them out of Terraform's tooling (which would otherwise try
	// to parse them as real .tf) while still embedding their bytes.
	raw, err := templateFS.ReadFile("templates/" + filename + ".tmpl")
	if err != nil {
		return nil, fmt.Errorf("read embedded template %s: %w", filename, err)
	}
	tmpl, err := template.New(filename).
		Funcs(funcMap).
		Option("missingkey=error").
		Parse(string(raw))
	if err != nil {
		return nil, fmt.Errorf("parse embedded template %s: %w", filename, err)
	}
	// Store the parsed result; concurrent stores resolve to the same value,
	// and Parse is deterministic so any winner is correct.
	tmplCache.Store(filename, tmpl)
	return tmpl, nil
}

// ErrSensitiveDefaultNotEmpty is returned when a contract flags a variable
// sensitive AND gives it a non-empty default: that default is a secret (or a
// placeholder for one) committed to the module repository, and the generated
// files must not repeat it. The module has to drop the default.
var ErrSensitiveDefaultNotEmpty = errors.New("sensitive variable declares a non-empty default")

// sensitiveVarDecl is one root-variable declaration row for variables.tf.
type sensitiveVarDecl struct {
	Name     string
	TypeExpr string
	// DefaultExpr is the RENDERED HCL default. Only the empty string default
	// ("") is ever carried, so an unfilled optional secret falls back to the
	// module's own default. Empty = no default line (required-with-no-default
	// must stay required).
	DefaultExpr string
}

// sensitiveNames returns the sorted names of the contract variables flagged
// sensitive. The contract flag is the sole criterion (D51); a nil contract
// means no sensitive variables.
func sensitiveNames(contract *registry.Contract) []string {
	if contract == nil {
		return nil
	}
	var out []string
	for _, v := range contract.Variables {
		if v.Sensitive {
			out = append(out, v.Name)
		}
	}
	sort.Strings(out)
	return out
}

// sensitiveVarDecls builds the variables.tf rows for the contract's sensitive
// variables. The type expression is the contract's declared Terraform type,
// taken verbatim (it already is HCL type syntax — e.g. "string",
// "map(string)"); an empty contract type falls back to string.
//
// Default rule: when the contract declares the empty string as the default,
// the SAME default is carried into the root variable declaration so an
// unfilled variable falls back to the module's own default instead of
// hard-failing the plan. Any other default is refused with
// ErrSensitiveDefaultNotEmpty — no value but "" is ever written for a
// sensitive variable. A sensitive variable with NO contract default stays
// default-less — a missing mandatory secret must fail loudly at plan time.
// User-filled values are never rendered regardless (they live only in the
// sealed form values).
func sensitiveVarDecls(contract *registry.Contract) ([]sensitiveVarDecl, error) {
	if contract == nil {
		return nil, nil
	}
	var out []sensitiveVarDecl
	for _, v := range contract.Variables {
		if !v.Sensitive {
			continue
		}
		typeExpr := strings.TrimSpace(v.Type)
		if typeExpr == "" {
			typeExpr = "string"
		}
		decl := sensitiveVarDecl{Name: v.Name, TypeExpr: typeExpr}
		if v.Default != nil {
			// Complex defaults (already nilled out by the extractor's
			// scalarDefault rule) never reach here. Only the empty string is
			// a legitimate default for a secret ("unset"); any other value is
			// kept out of both the generated file and the error.
			if s, ok := v.Default.(string); !ok || s != "" {
				return nil, fmt.Errorf("%w: %s: remove the default from the module", ErrSensitiveDefaultNotEmpty, v.Name)
			}
			decl.DefaultExpr = `""`
		}
		out = append(out, decl)
	}
	// Contract slice order is preserved (D19: input slice order is stable and
	// the contract comes from the DB as a JSON array).
	return out, nil
}

// afterPaths derives the Terramate `after` list for stack.tm.hcl from the
// cross-layer dependencies. MVP uses the upstream state_key's parent path as a
// stable relative reference; the orchestrator may override by pre-building the
// After list when relative-path semantics get richer (Phase 2 watch/after).
//
// The result is sorted for deterministic output (D19) regardless of upstream
// dependency map iteration order.
func afterPaths(deps []DependencyRef) []string {
	if len(deps) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(deps))
	out := make([]string, 0, len(deps))
	for _, d := range deps {
		if d.StateKey == "" {
			continue
		}
		// Lowercase for the after path — PathGenerator slugifies component
		// names to lowercase, but RecordStack may store display-name casing
		// ("VPC" from catalog display_name). Terramate directory matching is
		// case-sensitive, so after must match the on-disk (slugified) path.
		p := strings.ToLower(d.StateKey)
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		// Terramate resolves RELATIVE after-paths against the stack's OWN
		// directory (run/order.go computePaths), not the repo root. A
		// repo-root reference must be "/"-prefixed ("global/vpc-dev" would
		// resolve to global/vswitch-dev/global/vpc-dev → invalid path).
		out = append(out, "/"+p)
	}
	sort.Strings(out)
	return out
}
