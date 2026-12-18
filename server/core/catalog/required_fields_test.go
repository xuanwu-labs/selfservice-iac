package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ecsLikeSchema mirrors a real generated form: `required` is derived from the
// module contract at publish time (a variable without a default), while
// optional properties may carry an empty-string default and any description.
const ecsLikeSchema = `{"type":"object","required":["instance_type","instance_name","image_id"],"properties":{
	"image_id":{"type":"string","default":""},
	"instance_name":{"type":"string","default":""},
	"instance_type":{"type":"string","default":""},
	"description":{"type":"string","default":"","description":"实例描述"},
	"resource_group_id":{"type":"string","default":"","description":"留空则归入默认资源组"},
	"create":{"type":"boolean","default":true},
	"forced":{"type":"boolean","default":false}
}}`

// TestMissingRequiredFields pins the server-side required guard: a form value
// is mandatory exactly when the form schema lists it in `required` — the same
// rule the frontend applies. Defaults and description wording play no part.
func TestMissingRequiredFields(t *testing.T) {
	cases := []struct {
		name   string
		values map[string]string
		want   []string
	}{
		{
			name:   "empty submit misses exactly the required fields",
			values: map[string]string{},
			want:   []string{"image_id", "instance_name", "instance_type"},
		},
		{
			name: "empty string value counts as missing",
			values: map[string]string{
				"instance_type": "ecs.g7a.large",
				"instance_name": "web-1",
				"image_id":      "",
			},
			want: []string{"image_id"},
		},
		{
			name: "required fields filled and optionals omitted",
			values: map[string]string{
				"instance_type": "ecs.g7a.large",
				"instance_name": "web-1",
				"image_id":      "debian_12_x64",
			},
			want: []string{},
		},
		{
			name: "optional fields submitted empty are not required",
			values: map[string]string{
				"instance_type": "ecs.g7a.large",
				"instance_name": "web-1",
				"image_id":      "debian_12_x64",
				"description":   "",
			},
			want: []string{},
		},
		{
			name:   "schema with an empty required array validates nothing",
			values: map[string]string{},
			want:   []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			schema := ecsLikeSchema
			if tc.name == "schema with an empty required array validates nothing" {
				schema = `{"type":"object","required":[],"properties":{"vpc_cidr":{"type":"string"},"vpc_name":{"type":"string","default":""}}}`
			}
			got, err := MissingRequiredFields(schema, tc.values)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	t.Run("required is enforced by name even when the property is gone", func(t *testing.T) {
		got, err := MissingRequiredFields(`{"type":"object","required":["gone"],"properties":{}}`, map[string]string{})
		require.NoError(t, err)
		assert.Equal(t, []string{"gone"}, got)
	})

	t.Run("missing or null required array validates nothing", func(t *testing.T) {
		for _, schema := range []string{`{"type":"object","properties":{"a":{"type":"string"}}}`, `{"type":"object","required":null,"properties":{"a":{"type":"string"}}}`} {
			got, err := MissingRequiredFields(schema, map[string]string{})
			require.NoError(t, err)
			assert.Empty(t, got)
		}
	})

	t.Run("result is sorted regardless of schema order", func(t *testing.T) {
		schema := `{"required":["z_last","a_first","m_mid"],"properties":{"z_last":{"type":"string"},"a_first":{"type":"string"},"m_mid":{"type":"string"}}}`
		got, err := MissingRequiredFields(schema, map[string]string{})
		require.NoError(t, err)
		assert.Equal(t, []string{"a_first", "m_mid", "z_last"}, got)
	})

	t.Run("duplicate required names are reported once", func(t *testing.T) {
		got, err := MissingRequiredFields(`{"required":["a","a"],"properties":{"a":{"type":"string"}}}`, map[string]string{})
		require.NoError(t, err)
		assert.Equal(t, []string{"a"}, got)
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
