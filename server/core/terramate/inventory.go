// Package terramate — inventory.go: sanitized resource-inventory collection
// (D48/D49, mvp-close-out task 4.2). Two pure functions parse the raw stdout
// of `terraform output -json` and `terraform state pull`; CollectInventory
// (runner.go) executes them through the same Adapter + buildEnv credential
// path as plan/apply.
//
// Everything here feeds the stacks.outputs_json / stacks.resources_json
// columns (migration 024). The JSON shapes below are the persistence contract
// the lifecycle proto mapping mirrors verbatim, so they are pinned by
// inventory_test.go:
//
//	outputs:   [{"name": string, "value": string, "sensitive": bool}]
//	resources: [{"type","name","module","index","attributes": map[string]string}]
//
// D49 sanitization is enforced at parse time: sensitive output values are
// dropped (empty string), and resource attributes keep WHITELIST scalar keys
// only — no secret may reach the metadata database through this path.
package terramate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// StackOutput is one Terraform output as persisted in stacks.outputs_json.
// Sensitive outputs (D49) carry Value "" and Sensitive true.
type StackOutput struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Sensitive bool   `json:"sensitive"`
}

// StackResource is one deployed resource instance as persisted in
// stacks.resources_json. Module "" means the root module; Index "" means the
// resource has no count/for_each index. Attributes are whitelist scalar keys
// stringified (D49).
type StackResource struct {
	Type       string            `json:"type"`
	Name       string            `json:"name"`
	Module     string            `json:"module"`
	Index      string            `json:"index"`
	Attributes map[string]string `json:"attributes"`
}

// ParseTerraformOutputs parses `terraform output -json` stdout
// ({"<name>": {"value": <any>, "type": <tftype>, "sensitive": bool}}) into the
// sanitized persistence shape. Output values are rendered as display text:
// JSON strings keep their plain text; numbers/bools become their JSON text;
// objects/arrays keep their compact JSON form. Sensitive values are masked to
// "" (D49). Results are sorted by name for deterministic persistence.
func ParseTerraformOutputs(raw []byte) ([]StackOutput, error) {
	var tfOutputs map[string]struct {
		Value     json.RawMessage `json:"value"`
		Sensitive bool            `json:"sensitive"`
	}
	if err := json.Unmarshal(raw, &tfOutputs); err != nil {
		return nil, fmt.Errorf("terramate: parse terraform outputs: %w", err)
	}
	outs := make([]StackOutput, 0, len(tfOutputs))
	for name, o := range tfOutputs {
		value := ""
		if !o.Sensitive {
			value = outputValueText(o.Value)
		}
		outs = append(outs, StackOutput{Name: name, Value: value, Sensitive: o.Sensitive})
	}
	sort.Slice(outs, func(i, j int) bool { return outs[i].Name < outs[j].Name })
	return outs, nil
}

// outputValueText renders one raw output value as display text. JSON strings
// unwrap to their plain text; everything else keeps its compact JSON form so
// objects/arrays stay machine-readable. Corrupt JSON degrades to the raw text
// rather than failing the whole inventory.
func outputValueText(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err == nil {
		return compact.String()
	}
	return string(raw)
}

// inventoryAttrExactKeys is the D49 whitelist of resource attribute keys kept
// verbatim; any key with an "_id" suffix is also kept (identifiers only).
// Everything else — most notably password / private_key / secret material —
// is dropped before the inventory reaches the metadata database.
var inventoryAttrExactKeys = map[string]bool{
	"id":                true,
	"name":              true,
	"cidr_block":        true,
	"status":            true,
	"instance_type":     true,
	"availability_zone": true,
	"image_id":          true,
	"region":            true,
}

// inventoryAttrAllowed reports whether an attribute key survives D49
// sanitization: whitelisted exact keys plus the *_id identifier family.
func inventoryAttrAllowed(key string) bool {
	if inventoryAttrExactKeys[key] {
		return true
	}
	return strings.HasSuffix(key, "_id")
}

// inventoryAttrValue stringifies a scalar attribute value (string / number /
// bool). Non-scalars (objects, arrays, null) are rejected so the persisted
// attributes map stays flat strings.
func inventoryAttrValue(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, true
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String(), true
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return strconv.FormatBool(b), true
	}
	return "", false
}

// ParseTerraformState parses `terraform state pull` stdout into the sanitized
// persistence shape. Each state instance becomes one StackResource; the module
// address is kept ("" = root), the count/for_each index is rendered as text,
// and attributes keep whitelist scalar keys only (D49). Resource order follows
// the state document, which terraform emits deterministically.
func ParseTerraformState(raw []byte) ([]StackResource, error) {
	var tfState struct {
		Resources []struct {
			Module    string `json:"module"`
			Type      string `json:"type"`
			Name      string `json:"name"`
			Instances []struct {
				IndexKey   json.RawMessage            `json:"index_key"`
				Attributes map[string]json.RawMessage `json:"attributes"`
			} `json:"instances"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(raw, &tfState); err != nil {
		return nil, fmt.Errorf("terramate: parse terraform state: %w", err)
	}
	resources := make([]StackResource, 0, len(tfState.Resources))
	for _, r := range tfState.Resources {
		for _, inst := range r.Instances {
			attrs := make(map[string]string, len(inst.Attributes))
			for k, v := range inst.Attributes {
				if !inventoryAttrAllowed(k) {
					continue
				}
				if text, ok := inventoryAttrValue(v); ok {
					attrs[k] = text
				}
			}
			resources = append(resources, StackResource{
				Type:       r.Type,
				Name:       r.Name,
				Module:     r.Module,
				Index:      indexKeyText(inst.IndexKey),
				Attributes: attrs,
			})
		}
	}
	return resources, nil
}

// indexKeyText renders a state instance's index_key as text: strings verbatim
// (for_each), numbers as their JSON text (count). Empty raw message = no index.
func indexKeyText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err == nil {
		return compact.String()
	}
	return string(raw)
}

// StackInventory is the sanitized result of CollectInventory: parsed outputs
// and resources ready for stacks.outputs_json / stacks.resources_json.
type StackInventory struct {
	Outputs   []StackOutput
	Resources []StackResource
}

// inventoryCmdTimeout bounds each collection subprocess (D48 risk note: the
// two extra commands must not extend reconciling indefinitely; on timeout the
// collection fails and the pipeline moves on without changing the result).
const inventoryCmdTimeout = 2 * time.Minute

// CollectInventory runs `terraform output -json` and `terraform state pull`
// in dir — the same Adapter + buildEnv credential path RunPlan/RunApply use —
// and parses both into the sanitized StackInventory. Any subprocess or parse
// failure aborts the whole collection (the caller logs it and moves on; the
// request result is unaffected).
func (r *PlanApplyRunner) CollectInventory(ctx context.Context, dir string, pctx *PlanCtx) (*StackInventory, error) {
	if dir == "" {
		return nil, fmt.Errorf("terramate: CollectInventory dir is empty")
	}
	env, err := r.buildEnv(ctx, pctx)
	if err != nil {
		return nil, fmt.Errorf("terramate: collect inventory: %w", err)
	}

	outRes, err := r.runInventoryCmd(ctx, dir, env,
		[]string{"run", "--", r.tfBinary, "output", "-json", "-no-color"})
	if err != nil {
		return nil, fmt.Errorf("terramate: terraform output failed: %w", err)
	}
	stateRes, err := r.runInventoryCmd(ctx, dir, env,
		[]string{"run", "--", r.tfBinary, "state", "pull", "-no-color"})
	if err != nil {
		return nil, fmt.Errorf("terramate: state pull failed: %w", err)
	}

	outputs, err := ParseTerraformOutputs([]byte(outRes.Stdout))
	if err != nil {
		return nil, fmt.Errorf("terramate: %w", err)
	}
	resources, err := ParseTerraformState([]byte(stateRes.Stdout))
	if err != nil {
		return nil, fmt.Errorf("terramate: %w", err)
	}
	return &StackInventory{Outputs: outputs, Resources: resources}, nil
}

// runInventoryCmd runs one inventory subprocess under a per-command timeout,
// treating both a transport error and a non-zero exit as failure (stderr tail
// kept for the operator-facing log line).
func (r *PlanApplyRunner) runInventoryCmd(ctx context.Context, dir string, env, args []string) (RunResult, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, inventoryCmdTimeout)
	defer cancel()
	res, err := r.adapter.RunWithEnv(cmdCtx, dir, args, env)
	if err != nil {
		return res, fmt.Errorf("%v (exit %d, stderr tail: %s)", err, res.ExitCode, tail(res.Stderr, 400))
	}
	if res.ExitCode != 0 {
		return res, fmt.Errorf("exit %d, stderr tail: %s", res.ExitCode, tail(res.Stderr, 400))
	}
	return res, nil
}
