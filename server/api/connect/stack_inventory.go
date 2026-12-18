// stack_inventory.go: pure mapping helpers for the stacks inventory columns
// (mvp-close-out 4.6, D48/D49). The JSONB payloads are produced by the
// inventory collector with sensitive values already redacted; these functions
// only decode and carry the data into the proto Stack message — they never
// invent or re-mask content.
//
// Error contract: a malformed section returns an error so the handler can log
// it server-side and leave THAT section empty. It must NOT fail the row —
// one bad JSON blob may not drop the stack from the inventory listing.
package connect

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"time"

	lifecyclev1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/lifecycle"
)

// stackOutputJSON mirrors one element of the stacks.outputs_json array:
// {"name": string, "value": string, "sensitive": bool}. value is the
// JSON-encoded text of the Terraform output; sensitive outputs carry an
// empty value (redacted before storage, D49).
type stackOutputJSON struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Sensitive bool   `json:"sensitive"`
}

// stackResourceJSON mirrors one element of the stacks.resources_json array:
// {"type", "name", "module", "index", "attributes": map[string]string}.
// Empty module = root module; empty index = unindexed resource. attributes
// keep only identifier-class whitelist keys (D49).
type stackResourceJSON struct {
	Type       string            `json:"type"`
	Name       string            `json:"name"`
	Module     string            `json:"module"`
	Index      string            `json:"index"`
	Attributes map[string]string `json:"attributes"`
}

// parseStackOutputs decodes the stacks.outputs_json column bytes into proto
// messages. nil raw (SQL NULL, inventory never captured) and JSON null both
// yield (nil, nil); an empty array yields an empty slice. Malformed or
// non-array payloads yield an error for the caller to log.
func parseStackOutputs(raw []byte) ([]*lifecyclev1.StackOutput, error) {
	return parseJSONArray(raw, func(el stackOutputJSON) *lifecyclev1.StackOutput {
		return &lifecyclev1.StackOutput{
			Name:      el.Name,
			Value:     el.Value,
			Sensitive: el.Sensitive,
		}
	})
}

// parseStackResources decodes the stacks.resources_json column bytes into
// proto messages with the same NULL / empty / error contract as
// parseStackOutputs.
func parseStackResources(raw []byte) ([]*lifecyclev1.StackResource, error) {
	return parseJSONArray(raw, func(el stackResourceJSON) *lifecyclev1.StackResource {
		return &lifecyclev1.StackResource{
			Type:       el.Type,
			Name:       el.Name,
			Module:     el.Module,
			Index:      el.Index,
			Attributes: el.Attributes,
		}
	})
}

// parseJSONArray decodes a JSON column holding an array of T-shaped elements
// and maps each element to the proto message produced by conv. Shared NULL /
// null / empty / error semantics for both inventory sections.
func parseJSONArray[T any, R any](raw []byte, conv func(T) R) ([]R, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var elements []T
	if err := json.Unmarshal(raw, &elements); err != nil {
		return nil, fmt.Errorf("decode inventory json: %w", err)
	}
	if elements == nil { // JSON null
		return nil, nil
	}
	out := make([]R, 0, len(elements))
	for _, el := range elements {
		out = append(out, conv(el))
	}
	return out, nil
}

// applyInventoryColumns fills the proto Stack inventory fields from the raw
// stacks column values (outputs_json, resources_json, inventory_captured_at,
// last_request_id as scanned by the ListStacks / ListUpstreamStacks queries).
//
// Policy (spec "ListStacks 携带资源清单"): a malformed section is logged
// server-side and left empty so the row stays in the inventory; NULL scalars
// map to the proto empty-string convention (empty last_request_id = unknown,
// empty inventory_captured_at = never captured).
func applyInventoryColumns(
	stack *lifecyclev1.Stack,
	outputsRaw, resourcesRaw []byte,
	capturedAt *time.Time,
	lastRequestID *int64,
) {
	outputs, err := parseStackOutputs(outputsRaw)
	if err != nil {
		log.Printf("[lifecycle] stack %s: dropping unreadable outputs_json: %v", stack.Id, err)
	}
	resources, err := parseStackResources(resourcesRaw)
	if err != nil {
		log.Printf("[lifecycle] stack %s: dropping unreadable resources_json: %v", stack.Id, err)
	}
	stack.Outputs = outputs
	stack.Resources = resources
	if capturedAt != nil {
		stack.InventoryCapturedAt = capturedAt.Format(time.RFC3339)
	}
	if lastRequestID != nil {
		stack.LastRequestId = strconv.FormatInt(*lastRequestID, 10)
	}
}

// applyStackTimes carries the stacks row timestamps into created_at /
// updated_at as RFC3339 (same convention as inventory_captured_at). The zero
// time leaves its field empty: ListUpstreamStacks does not select the columns,
// so its candidates carry none.
func applyStackTimes(stack *lifecyclev1.Stack, createdAt, updatedAt time.Time) {
	if !createdAt.IsZero() {
		stack.CreatedAt = createdAt.Format(time.RFC3339)
	}
	if !updatedAt.IsZero() {
		stack.UpdatedAt = updatedAt.Format(time.RFC3339)
	}
}
