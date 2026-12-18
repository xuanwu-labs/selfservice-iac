// stack_inventory_test.go: pins the stacks.outputs_json / resources_json →
// proto mapping seam (mvp-close-out 4.6). The JSON columns are written by the
// inventory collector (D48) with sensitive values already redacted (D49); the
// parser must carry them verbatim and never fabricate content. A malformed
// section must surface as an error so the handler can log it server-side and
// leave THAT section empty — one bad JSON blob must not drop the whole stack
// row from the inventory.
package connect

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	lifecyclev1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/lifecycle"
)

func TestParseStackOutputs(t *testing.T) {
	tests := []struct {
		name    string
		raw     []byte // nil = SQL NULL (not captured yet)
		want    []*lifecyclev1.StackOutput
		wantErr bool
	}{
		{
			name: "NULL column (not captured) yields nil without error",
			raw:  nil,
			want: nil,
		},
		{
			name: "JSON null yields nil without error",
			raw:  []byte(`null`),
			want: nil,
		},
		{
			name: "empty array yields empty slice without error",
			raw:  []byte(`[]`),
			want: []*lifecyclev1.StackOutput{},
		},
		{
			name: "outputs carry name, JSON-text value and sensitive flag verbatim",
			raw: []byte(`[
				{"name": "vpc_id", "value": "\"vpc-123\"", "sensitive": false},
				{"name": "db_password", "value": "", "sensitive": true}
			]`),
			want: []*lifecyclev1.StackOutput{
				{Name: "vpc_id", Value: `"vpc-123"`, Sensitive: false},
				{Name: "db_password", Value: "", Sensitive: true},
			},
		},
		{
			name:    "malformed JSON surfaces an error (handler logs, section stays empty)",
			raw:     []byte(`[{"name": "broken"`),
			wantErr: true,
		},
		{
			name:    "non-array payload surfaces an error",
			raw:     []byte(`{"name": "not-an-array"}`),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseStackOutputs(tt.raw)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseStackResources(t *testing.T) {
	tests := []struct {
		name    string
		raw     []byte // nil = SQL NULL (not captured yet)
		want    []*lifecyclev1.StackResource
		wantErr bool
	}{
		{
			name: "NULL column (not captured) yields nil without error",
			raw:  nil,
			want: nil,
		},
		{
			name: "JSON null yields nil without error",
			raw:  []byte(`null`),
			want: nil,
		},
		{
			name: "empty array yields empty slice without error",
			raw:  []byte(`[]`),
			want: []*lifecyclev1.StackResource{},
		},
		{
			name: "resource row maps type/name/module/index/attributes",
			raw: []byte(`[
				{
					"type": "alicloud_vswitch",
					"name": "main",
					"module": "module.vpc",
					"index": "",
					"attributes": {"id": "vsw-abc", "cidr_block": "10.0.0.0/24", "status": "Available"}
				},
				{
					"type": "alicloud_instance",
					"name": "app",
					"module": "",
					"index": "0",
					"attributes": null
				}
			]`),
			want: []*lifecyclev1.StackResource{
				{
					Type:   "alicloud_vswitch",
					Name:   "main",
					Module: "module.vpc",
					Index:  "",
					Attributes: map[string]string{
						"id":         "vsw-abc",
						"cidr_block": "10.0.0.0/24",
						"status":     "Available",
					},
				},
				{
					Type:       "alicloud_instance",
					Name:       "app",
					Module:     "",
					Index:      "0",
					Attributes: nil, // JSON null attributes -> empty map
				},
			},
		},
		{
			name:    "malformed JSON surfaces an error (handler logs, section stays empty)",
			raw:     []byte(`[{"type": "alicloud_vswitch",`),
			wantErr: true,
		},
		{
			name:    "non-array payload surfaces an error",
			raw:     []byte(`"resources"`),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseStackResources(tt.raw)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestApplyInventoryColumns(t *testing.T) {
	capturedAt := time.Date(2026, 12, 19, 8, 30, 0, 0, time.UTC)
	requestID := int64(4611686018427387904)

	t.Run("NULL scalars and sections map to the empty convention", func(t *testing.T) {
		stack := &lifecyclev1.Stack{Id: "1"}
		applyInventoryColumns(stack, nil, nil, nil, nil)
		assert.Empty(t, stack.Outputs)
		assert.Empty(t, stack.Resources)
		assert.Empty(t, stack.InventoryCapturedAt, "never captured must stay empty")
		assert.Empty(t, stack.LastRequestId, "no last request must stay empty")
	})

	t.Run("captured data and scalars are carried into the proto", func(t *testing.T) {
		stack := &lifecyclev1.Stack{Id: "2"}
		outputs := []byte(`[{"name":"vpc_id","value":"\"vpc-1\"","sensitive":false}]`)
		resources := []byte(`[{"type":"alicloud_vpc","name":"main","module":"","index":"","attributes":{"id":"vpc-1"}}]`)
		applyInventoryColumns(stack, outputs, resources, &capturedAt, &requestID)
		require.Len(t, stack.Outputs, 1)
		assert.Equal(t, "vpc_id", stack.Outputs[0].Name)
		require.Len(t, stack.Resources, 1)
		assert.Equal(t, "alicloud_vpc", stack.Resources[0].Type)
		assert.Equal(t, "2026-12-19T08:30:00Z", stack.InventoryCapturedAt, "must be RFC3339")
		assert.Equal(t, "4611686018427387904", stack.LastRequestId, "BIGINT must be a decimal string")
	})

	t.Run("one malformed section does not drop the row or the other section", func(t *testing.T) {
		stack := &lifecyclev1.Stack{Id: "3"}
		applyInventoryColumns(stack, []byte(`[{"broken"`), []byte(`[]`), &capturedAt, nil)
		assert.Empty(t, stack.Outputs, "malformed section must be empty")
		assert.Empty(t, stack.Resources)
		assert.Equal(t, "2026-12-19T08:30:00Z", stack.InventoryCapturedAt, "scalars must survive a bad section")
	})
}

// ListStacks scanned created_at / updated_at and then dropped them, so the
// resource inventory's "deployed at" column stayed empty for every stack.
func TestApplyStackTimes(t *testing.T) {
	created := time.Date(2026, 12, 19, 4, 6, 11, 0, time.FixedZone("CST", 8*3600))
	updated := created.Add(3 * time.Minute)

	t.Run("row timestamps are carried as RFC3339", func(t *testing.T) {
		stack := &lifecyclev1.Stack{Id: "1"}
		applyStackTimes(stack, created, updated)
		assert.Equal(t, "2026-12-19T04:06:11+08:00", stack.CreatedAt)
		assert.Equal(t, "2026-12-19T04:09:11+08:00", stack.UpdatedAt)
	})

	t.Run("a zero time leaves the field empty", func(t *testing.T) {
		stack := &lifecyclev1.Stack{Id: "2"}
		applyStackTimes(stack, time.Time{}, time.Time{})
		assert.Empty(t, stack.CreatedAt)
		assert.Empty(t, stack.UpdatedAt)
	})
}
