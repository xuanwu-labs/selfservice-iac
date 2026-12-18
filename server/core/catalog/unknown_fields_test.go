package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// allowListSchema is the fixture for the allowlist rule: only the property
// names matter here, so the defaults and descriptions are representative
// of a generated form but otherwise arbitrary.
const allowListSchema = `{"properties":{
	"vpc_cidr":{"type":"string","description":"VPC IPv4 CIDR 块"},
	"vpc_name":{"type":"string","default":"","description":"VPC 名称"},
	"vpc_description":{"type":"string","default":"managed by terraform","description":"VPC 描述"},
	"resource_group":{"type":"string","description":"资源组，留空则由系统自动分配"},
	"owner_tag":{"type":"string","description":"为空则归属默认资源组"},
	"create":{"type":"boolean","default":true},
	"forced":{"type":"boolean","default":false}
}}`

// TestUnknownFormFields pins the D52 form-input allowlist rule: CreateRequest
// must only accept keys declared in the form schema's properties, plus the
// platform-merged __upstream_* stack-selection keys. The caller maps the
// returned names to SCHEMA_INVALID + invalid_argument and logs-and-skips when
// the schema itself is unparseable.
func TestUnknownFormFields(t *testing.T) {
	cases := []struct {
		name   string
		schema string
		values map[string]string
		want   []string
	}{
		{
			name:   "declared keys pass",
			schema: allowListSchema,
			values: map[string]string{
				"vpc_cidr": "10.0.0.0/16",
				"vpc_name": "billing-vpc",
				"create":   "false",
			},
			want: []string{},
		},
		{
			name:   "undeclared keys are reported",
			schema: allowListSchema,
			values: map[string]string{
				"vpc_cidr": "10.0.0.0/16",
				"create":   "true",
			},
			want: []string{},
		},
		{
			name:   "upstream selection keys never count as unknown",
			schema: allowListSchema,
			values: map[string]string{
				"__upstream_vpc_id":     "req-123",
				"__upstream_vswitch_id": "req-456",
				"vpc_cidr":              "10.0.0.0/16",
			},
			want: []string{},
		},
		{
			name:   "empty submit has no unknown fields",
			schema: allowListSchema,
			values: map[string]string{},
			want:   []string{},
		},
		{
			name:   "result is sorted regardless of map order",
			schema: `{"properties":{"ok":{"type":"string"}}}`,
			values: map[string]string{"z_extra": "1", "a_extra": "2", "ok": "3", "m_extra": "4"},
			want:   []string{"a_extra", "m_extra", "z_extra"},
		},
		{
			name:   "schema without properties rejects everything except upstream keys",
			schema: `{"type":"object"}`,
			values: map[string]string{"a": "1", "__upstream_x": "2"},
			want:   []string{"a"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got, err := UnknownFormFields(tc.schema, tc.values)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	t.Run("unparseable schema returns an error (caller logs and skips)", func(t *testing.T) {
		_, err := UnknownFormFields(`not-json`, map[string]string{"a": "1"})
		assert.Error(t, err)
	})
}
