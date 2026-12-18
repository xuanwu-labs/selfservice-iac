// inventory_test.go: pins the sanitized-inventory parsing contract (D48/D49,
// mvp-close-out tasks 4.2/4.3). The persisted JSON shape is the contract the
// lifecycle proto mapping will mirror verbatim:
//
//	outputs:  [{"name": string, "value": string, "sensitive": bool}]
//	resources:[{"type","name","module","index","attributes": map[string]string}]
//
// Sensitive outputs MUST carry an empty value; resource attributes MUST keep
// whitelist scalar keys only (password / private_key et al. dropped).
package terramate

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// statePullFixture is the relevant subset of a `terraform state pull` document
// (the shape documented in the mvp-close-out spec delta: version + resources[]
// with module/type/name/provider + instances[] carrying index_key/attributes).
const statePullFixture = `{
	"version": 5,
	"resources": [
		{
			"module": "module.vpc",
			"type": "alicloud_vswitch",
			"name": "default",
			"provider": "provider[\"registry.terraform.io/aliyun/alicloud\"]",
			"instances": [
				{
					"index_key": 0,
					"attributes": {
						"id": "vsw-abc",
						"cidr_block": "10.0.1.0/24",
						"vpc_id": "vpc-1",
						"status": "Available",
						"password": "s3cret",
						"private_key": "-----BEGIN RSA PRIVATE KEY-----",
						"description": "long free text nobody whitelisted",
						"tags": {"env": "dev"}
					}
				}
			]
		},
		{
			"type": "alicloud_security_group",
			"name": "web",
			"provider": "provider[\"registry.terraform.io/aliyun/alicloud\"]",
			"instances": [
				{
					"attributes": {
						"id": "sg-1",
						"name": "web-sg",
						"region": "cn-hangzhou"
					}
				}
			]
		}
	]
}`

// TestParseTerraformState pins `terraform state pull` parsing: one entry per
// state instance, module address kept ("" = root), count index rendered as
// text, attributes reduced to whitelist scalar keys (D49).
func TestParseTerraformState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		raw     string
		want    []StackResource
		wantErr bool
	}{
		{
			name: "module resource keeps module address and drops non-whitelist attributes",
			raw:  statePullFixture,
			want: []StackResource{
				{
					Type:   "alicloud_vswitch",
					Name:   "default",
					Module: "module.vpc",
					Index:  "0",
					Attributes: map[string]string{
						"id":         "vsw-abc",
						"cidr_block": "10.0.1.0/24",
						"vpc_id":     "vpc-1",
						"status":     "Available",
					},
				},
				{
					Type:   "alicloud_security_group",
					Name:   "web",
					Module: "",
					Index:  "",
					Attributes: map[string]string{
						"id":     "sg-1",
						"name":   "web-sg",
						"region": "cn-hangzhou",
					},
				},
			},
		},
		{
			name: "password and private_key attributes are dropped (D49)",
			raw: `{"version": 4, "resources": [{
				"type": "alicloud_instance", "name": "app",
				"instances": [{"attributes": {
					"id": "i-1", "password": "hunter2",
					"private_key": "BEGIN RSA", "public_key": "not-whitelisted-either"
				}}]
			}]}`,
			want: []StackResource{
				{
					Type: "alicloud_instance", Name: "app", Module: "", Index: "",
					Attributes: map[string]string{"id": "i-1"},
				},
			},
		},
		{
			name: "for_each string index is kept verbatim",
			raw: `{"resources": [{
				"type": "alicloud_bucket", "name": "logs",
				"instances": [{"index_key": "prod", "attributes": {"id": "bkt-1"}}]
			}]}`,
			want: []StackResource{
				{
					Type: "alicloud_bucket", Name: "logs", Module: "", Index: "prod",
					Attributes: map[string]string{"id": "bkt-1"},
				},
			},
		},
		{
			name: "numeric and boolean attribute values become text",
			raw: `{"resources": [{
				"type": "alicloud_slb", "name": "lb",
				"instances": [{"attributes": {"id": "lb-1", "listener_id": 42, "status": true}}]
			}]}`,
			want: []StackResource{
				{
					Type: "alicloud_slb", Name: "lb", Module: "", Index: "",
					Attributes: map[string]string{"id": "lb-1", "listener_id": "42", "status": "true"},
				},
			},
		},
		{
			name: "non-scalar whitelist key is dropped",
			raw: `{"resources": [{
				"type": "x", "name": "y",
				"instances": [{"attributes": {"id": "1", "tags": {"a": "b"}, "security_group_ids": ["sg"]}}]
			}]}`,
			want: []StackResource{
				{Type: "x", Name: "y", Module: "", Index: "", Attributes: map[string]string{"id": "1"}},
			},
		},
		{
			name: "instances without index_key yield empty index",
			raw: `{"resources": [{
				"type": "t", "name": "n",
				"instances": [{"attributes": {"id": "9"}}]
			}]}`,
			want: []StackResource{
				{Type: "t", Name: "n", Module: "", Index: "", Attributes: map[string]string{"id": "9"}},
			},
		},
		{
			name: "no resources yields empty list",
			raw:  `{"version": 5, "resources": []}`,
			want: []StackResource{},
		},
		{
			name:    "invalid JSON errors",
			raw:     `{broken`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseTerraformState([]byte(tt.raw))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestStackResourceJSONShape pins the persisted resources_json element shape:
// exactly type / name / module / index / attributes (attributes are string
// maps).
func TestStackResourceJSONShape(t *testing.T) {
	t.Parallel()
	got, err := ParseTerraformState([]byte(`{"resources": [{
		"module": "module.net", "type": "alicloud_vswitch", "name": "main",
		"instances": [{"index_key": 2, "attributes": {"id": "vsw-1", "password": "pw"}}]
	}]}`))
	require.NoError(t, err)
	require.Len(t, got, 1)

	b, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `[{
		"type": "alicloud_vswitch",
		"name": "main",
		"module": "module.net",
		"index": "2",
		"attributes": {"id": "vsw-1"}
	}]`, string(b))
}

// TestParseTerraformOutputs pins `terraform output -json` parsing: plain
// scalars become display strings, objects/arrays keep their JSON text form,
// and sensitive values are masked to "" with sensitive=true (D49).
func TestParseTerraformOutputs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		raw     string
		want    []StackOutput
		wantErr bool
	}{
		{
			name:    "empty object yields no outputs",
			raw:     `{}`,
			want:    []StackOutput{},
			wantErr: false,
		},
		{
			name: "string output keeps its plain text",
			raw:  `{"vpc_id": {"value": "vpc-abc123", "type": "string"}}`,
			want: []StackOutput{
				{Name: "vpc_id", Value: "vpc-abc123", Sensitive: false},
			},
		},
		{
			name: "sensitive output is masked to empty value (D49)",
			raw:  `{"db_password": {"value": "s3cret-pw", "type": "string", "sensitive": true}}`,
			want: []StackOutput{
				{Name: "db_password", Value: "", Sensitive: true},
			},
		},
		{
			name: "number output becomes its JSON text",
			raw:  `{"subnet_count": {"value": 3, "type": "number"}}`,
			want: []StackOutput{
				{Name: "subnet_count", Value: "3", Sensitive: false},
			},
		},
		{
			name: "bool output becomes its JSON text",
			raw:  `{"enable_log": {"value": true, "type": "bool"}}`,
			want: []StackOutput{
				{Name: "enable_log", Value: "true", Sensitive: false},
			},
		},
		{
			name: "object output keeps JSON form",
			raw:  `{"tags": {"value": {"env": "dev", "team": "infra"}, "type": "object"}}`,
			want: []StackOutput{
				{Name: "tags", Value: `{"env":"dev","team":"infra"}`, Sensitive: false},
			},
		},
		{
			name: "array output keeps JSON form",
			raw:  `{"zones": {"value": ["cn-hangzhou-a", "cn-hangzhou-b"], "type": "list"}}`,
			want: []StackOutput{
				{Name: "zones", Value: `["cn-hangzhou-a","cn-hangzhou-b"]`, Sensitive: false},
			},
		},
		{
			name: "mixed outputs are all returned",
			raw: `{
				"vpc_id":       {"value": "vpc-1", "type": "string"},
				"api_password": {"value": "hunter2", "type": "string", "sensitive": true},
				"replicas":     {"value": 2, "type": "number"}
			}`,
			want: []StackOutput{
				{Name: "api_password", Value: "", Sensitive: true},
				{Name: "replicas", Value: "2", Sensitive: false},
				{Name: "vpc_id", Value: "vpc-1", Sensitive: false},
			},
		},
		{
			name:    "invalid JSON errors",
			raw:     `not-json`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseTerraformOutputs([]byte(tt.raw))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestStackOutputJSONShape pins the persisted outputs_json element shape:
// exactly the keys name / value / sensitive, sensitive masked as "".
func TestStackOutputJSONShape(t *testing.T) {
	t.Parallel()
	got, err := ParseTerraformOutputs([]byte(
		`{"vpc_id": {"value": "vpc-1", "type": "string"},
		  "db_password": {"value": "pw", "type": "string", "sensitive": true}}`))
	require.NoError(t, err)

	b, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"name": "db_password", "value": "", "sensitive": true},
		{"name": "vpc_id", "value": "vpc-1", "sensitive": false}
	]`, string(b))
}
