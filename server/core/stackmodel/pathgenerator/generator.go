// Package pathgenerator implements the D29 layer-first Path Contract.
//
// PathGenerator is a PURE FUNCTION: given a StackMeta (layer/tenant/team/space/
// component/env) + a path_template (from layer_rule_set_versions.layers_json),
// it outputs the stack identity quadruple: repo_path + state_key + stack_id +
// terramate_tags. It does NOT access the DB — the caller resolves team slug
// and layer template before calling Generate.
//
// codegen (W2) MUST call this component; it MUST NOT string-concatenate paths.
package pathgenerator

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"text/template"
)

// StackMeta is the input to PathGenerator. All fields are slugs (human-readable
// identifiers), NOT database IDs. The caller (codegen) is responsible for
// resolving IDs to slugs before calling Generate:
//   - Team: from teams.slug (JOIN teams ON stacks.owner_team_id = teams.id)
//   - Tenant: from stacks.tenant_id (already TEXT slug)
//   - Space: from spaces.name (nullable; empty = no space segment)
type StackMeta struct {
	Layer     string // "global" | "middleware" | "application"
	Tenant    string // "platform-default" | "corp-a"
	Team      string // "team-a" | "dba" (empty for global/middleware layers)
	Space     string // "orders" (empty = no space segment, only for application)
	Component string // "vpc" | "rds" | "ecs"
	Env       string // "prod" | "dev" | "staging" | "dr"
}

// PathResult is the stack identity quadruple (D29). All four fields are
// generated atomically in one call to ensure consistency.
type PathResult struct {
	RepoPath      string   // "application/platform-default/team-a/orders/ecs-prod"
	StateKey      string   // default = RepoPath (MVP; can diverge in Phase 2)
	StackID       string   // "application-platform-default-team-a-orders-ecs-prod"
	TerramateTags []string // ["layer:application","tenant:platform-default",...]
}

// PathGenerator renders path templates into the identity quadruple.
// It holds no state — the same input always produces the same output
// (deterministic, required by D19 codegen determinism).
type PathGenerator struct{}

// NewPathGenerator returns a PathGenerator.
func NewPathGenerator() *PathGenerator { return &PathGenerator{} }

// Generate renders the path_template (Go text/template syntax) with StackMeta
// and derives the full identity quadruple.
//
// The template comes from layer_rule_set_versions.layers_json[path_template].
// Example templates (seed v1):
//
//	global:      "global/{{.component}}-{{.tenant}}-{{.env}}"
//	middleware:  "middleware/{{.tenant}}/{{.component}}-{{.env}}"
//	application: "application/{{.tenant}}/{{.team}}/{{if .space}}{{.space}}/{{end}}{{.component}}-{{.env}}"
func (g *PathGenerator) Generate(meta StackMeta, pathTemplate string) (*PathResult, error) {
	if pathTemplate == "" {
		return nil, fmt.Errorf("pathgenerator: path_template is empty for layer %q", meta.Layer)
	}

	// Render the path template. Seed templates use lowercase keys (e.g.
	// {{.tenant}}, {{.team}}) which don't match Go exported field names.
	// Pass a map with lowercase keys to bridge the gap.
	//
	// P1-4/P2-1 fix: Option("missingkey=error") makes a typo'd template key
	// (e.g. {{.teannt}}) a hard error instead of silently rendering empty string.
	tmpl, err := template.New("path").Option("missingkey=error").Parse(pathTemplate)
	if err != nil {
		return nil, fmt.Errorf("pathgenerator: parse template %q: %w", pathTemplate, err)
	}
	var buf bytes.Buffer
	tmplData := map[string]string{
		"layer":     meta.Layer,
		"tenant":    meta.Tenant,
		"team":      meta.Team,
		"space":     meta.Space,
		"component": meta.Component,
		"env":       meta.Env,
	}
	if err := tmpl.Execute(&buf, tmplData); err != nil {
		return nil, fmt.Errorf("pathgenerator: execute template: %w", err)
	}
	repoPath := strings.TrimSuffix(buf.String(), "/")

	// Derive stack_id: replace "/" with "-" (filesystem-safe + human-readable).
	// P1-3 fix: lowercase + validate against D29 contract (^[-a-z0-9]{1,64}$).
	stackID := strings.ToLower(strings.ReplaceAll(repoPath, "/", "-"))
	if err := validateStackID(stackID); err != nil {
		return nil, fmt.Errorf("pathgenerator: invalid stack_id from path %q: %w", repoPath, err)
	}

	// Derive terramate_tags from metadata (all non-empty fields).
	tags := buildTags(meta)

	return &PathResult{
		RepoPath:      repoPath,
		StateKey:      repoPath, // MVP: state_key = repo_path (Phase 2 can diverge)
		StackID:       stackID,
		TerramateTags: tags,
	}, nil
}

// validateStackID checks the derived stack_id against the D29 Terramate contract:
// lowercase, alphanumeric + hyphen, ≤64 chars. Returns an error if invalid.
var stackIDChars = "abcdefghijklmnopqrstuvwxyz0123456789-"

func validateStackID(id string) error {
	if len(id) == 0 {
		return fmt.Errorf("stack_id is empty")
	}
	if len(id) > 64 {
		return fmt.Errorf("stack_id length %d exceeds 64-char Terramate limit: %q", len(id), id)
	}
	for i, c := range id {
		if !strings.ContainsRune(stackIDChars, c) {
			return fmt.Errorf("stack_id contains invalid char %q at pos %d: %q", string(c), i, id)
		}
	}
	return nil
}

// buildTags constructs the Terramate tags array from StackMeta. Only non-empty
// values are emitted — terramate rejects "key:" with empty value (invalid tag).
// Global layer typically has no team/space; a request without tenant gets no
// tenant tag (defaults are applied upstream by the resolver).
func buildTags(meta StackMeta) []string {
	var tags []string
	if meta.Layer != "" {
		tags = append(tags, "layer:"+meta.Layer)
	}
	if meta.Tenant != "" {
		tags = append(tags, "tenant:"+meta.Tenant)
	}
	if meta.Env != "" {
		tags = append(tags, "env:"+meta.Env)
	}
	if meta.Component != "" {
		tags = append(tags, "component:"+meta.Component)
	}
	if meta.Team != "" {
		tags = append(tags, "team:"+meta.Team)
	}
	if meta.Space != "" {
		tags = append(tags, "space:"+meta.Space)
	}
	return tags
}

// Slugify converts a display name to a slug-safe PathGenerator component:
// lowercase, spaces → hyphens, non-[a-z0-9_-] stripped. "ECS Instance" →
// "ecs-instance". Shared by the codegen resolver AND the lifecycle stack
// recorder so both derive identical paths from the same display name (D19
// determinism — the two must never diverge).
func Slugify(name string) string {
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

// LayerPathTemplate returns the D29 path template for a layer. Both codegen
// and the stack recorder MUST call this — never inline their own template,
// or repo_path diverges between generated code and the stacks table.
func LayerPathTemplate(layer string) string {
	switch layer {
	case "global":
		return "global/{{.component}}-{{.env}}"
	case "middleware":
		return "middleware/{{.component}}-{{.env}}"
	default:
		return "application/{{.team}}/{{.component}}-{{.env}}"
	}
}

// ParseLayersJSON extracts {logical_id: path_template} from a
// layer_rule_set_versions.layers_json document. Both the codegen resolver
// and the lifecycle stack recorder call this — ONE interpretation of the DB
// authority (D24). Malformed input yields an empty map (callers fall back to
// LayerPathTemplate); entries without a template are skipped.
func ParseLayersJSON(layersJSON []byte) map[string]string {
	type layerEntry struct {
		LogicalID    string `json:"logical_id"`
		PathTemplate string `json:"path_template"`
	}
	var entries []layerEntry
	if err := json.Unmarshal(layersJSON, &entries); err != nil {
		return nil
	}
	out := make(map[string]string, len(entries))
	for _, e := range entries {
		if e.LogicalID != "" && e.PathTemplate != "" {
			out[e.LogicalID] = e.PathTemplate
		}
	}
	return out
}
