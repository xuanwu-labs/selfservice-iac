package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// vpcLikeSchema mirrors the real golden form shape: a no-default CIDR, an
// empty-string default (counts as NO usable default per the W29 B4 rule), a
// filled default, two "留空/为空"-marked emptyables, and boolean defaults.
const vpcLikeSchema = `{"properties":{
	"vpc_cidr":{"type":"string","description":"VPC IPv4 CIDR 块"},
	"vpc_name":{"type":"string","default":"","description":"VPC 名称"},
	"vpc_description":{"type":"string","default":"managed by terraform","description":"VPC 描述"},
	"resource_group":{"type":"string","description":"资源组，留空则由系统自动分配"},
	"owner_tag":{"type":"string","description":"为空则归属默认资源组"},
	"create":{"type":"boolean","default":true},
	"forced":{"type":"boolean","default":false}
}}`

// TestMissingRequiredFields pins the server-side golden-form required guard
// (W29 B4, seam D): a property with no usable default whose description does
// NOT mark it emptyable ("留空"/"为空") must arrive non-empty.
func TestMissingRequiredFields(t *testing.T) {
	cases := []struct {
		name   string
		values map[string]string
		want   []string
	}{
		{
			name:   "empty submit misses the no-default and empty-default fields",
			values: map[string]string{},
			want:   []string{"vpc_cidr", "vpc_name"},
		},
		{
			name: "empty string value counts as missing",
			values: map[string]string{
				"vpc_cidr": "",
				"vpc_name": "billing-vpc",
			},
			want: []string{"vpc_cidr"},
		},
		{
			name: "filled values produce no missing fields",
			values: map[string]string{
				"vpc_cidr": "10.0.0.0/16",
				"vpc_name": "billing-vpc",
			},
			want: []string{},
		},
		{
			name:   "catalog-style default satisfies the field",
			values: map[string]string{"vpc_cidr": "10.0.0.0/16", "vpc_name": "v"},
			want:   []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := MissingRequiredFields(vpcLikeSchema, tc.values)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	t.Run("emptyable-marked descriptions allow empty values", func(t *testing.T) {
		got, err := MissingRequiredFields(vpcLikeSchema, map[string]string{
			"vpc_cidr":       "10.0.0.0/16",
			"vpc_name":       "v",
			"resource_group": "",
			"owner_tag":      "",
		})
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("boolean defaults count as usable", func(t *testing.T) {
		schema := `{"properties":{"forced":{"type":"boolean","default":false},"create":{"type":"boolean","default":true}}}`
		got, err := MissingRequiredFields(schema, map[string]string{})
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("result is sorted regardless of map order", func(t *testing.T) {
		schema := `{"properties":{"z_last":{"type":"string"},"a_first":{"type":"string"},"m_mid":{"type":"string"}}}`
		got, err := MissingRequiredFields(schema, map[string]string{})
		require.NoError(t, err)
		assert.Equal(t, []string{"a_first", "m_mid", "z_last"}, got)
	})

	t.Run("schema without properties validates nothing", func(t *testing.T) {
		got, err := MissingRequiredFields(`{"type":"object"}`, map[string]string{})
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("unparseable schema returns an error", func(t *testing.T) {
		_, err := MissingRequiredFields(`not-json`, map[string]string{})
		assert.Error(t, err)
	})
}
