package registry

// Table-driven tests for SuggestDependencies (pure matcher): name-match
// suggestions, default-var handling, declared/self exclusion, no-match, and
// deterministic disambiguation when several upstreams expose the same key.

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSuggestDependencies(t *testing.T) {
	suggestedDescription := "注册时按变量名与上游输出同名匹配的自动建议，请确认后保存"

	tests := []struct {
		name       string
		selfModule string
		vars       []ContractVariable
		declared   map[string]bool
		upstreams  []UpstreamOutput
		want       []ModuleDependencyInput
	}{
		{
			name:       "name match suggests the upstream dependency",
			selfModule: "vswitch",
			vars: []ContractVariable{
				{Name: "vpc_id", Type: "string", Required: true},
				{Name: "cidr", Type: "string", Default: "172.31.0.0/16"},
			},
			upstreams: []UpstreamOutput{
				{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"},
			},
			want: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnLayer:  "global",
				DependsOnModule: "vpc",
				OutputKey:       "vpc_id",
				Required:        true,
				Description:     suggestedDescription,
			}},
		},
		{
			name:       "default-valued var is suggested but not required",
			selfModule: "vswitch",
			vars:       []ContractVariable{{Name: "vpc_id", Type: "string", Default: ""}},
			upstreams: []UpstreamOutput{
				{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"},
			},
			want: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnLayer:  "global",
				DependsOnModule: "vpc",
				OutputKey:       "vpc_id",
				Required:        false,
				Description:     suggestedDescription,
			}},
		},
		{
			name:       "already declared vars and self outputs are skipped",
			selfModule: "vswitch",
			vars: []ContractVariable{
				{Name: "vpc_id", Required: true},
				{Name: "vswitch_id", Required: true},
			},
			declared: map[string]bool{"vpc_id": true},
			upstreams: []UpstreamOutput{
				{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"},
				{ModuleName: "vswitch", Layer: "global", OutputKey: "vswitch_id"},
			},
			want: []ModuleDependencyInput{},
		},
		{
			name:       "no matching upstream output yields no suggestions",
			selfModule: "vpc",
			vars:       []ContractVariable{{Name: "cidr", Required: true}},
			upstreams: []UpstreamOutput{
				{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"},
			},
			want: []ModuleDependencyInput{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SuggestDependencies(tt.selfModule, tt.vars, tt.declared, tt.upstreams)
			require.Len(t, got, len(tt.want))
			for i := range tt.want {
				assert.Equal(t, tt.want[i].VariableName, got[i].VariableName)
				assert.Equal(t, tt.want[i].DependsOnModule, got[i].DependsOnModule)
				assert.Equal(t, tt.want[i].DependsOnLayer, got[i].DependsOnLayer)
				assert.Equal(t, tt.want[i].OutputKey, got[i].OutputKey)
				assert.Equal(t, tt.want[i].Required, got[i].Required)
				assert.Equal(t, tt.want[i].Description, got[i].Description)
			}
		})
	}
}

func TestSuggestDependencies_AmbiguousOutputPicksAlphabeticallyFirst(t *testing.T) {
	vars := []ContractVariable{{Name: "vpc_id", Required: true}}
	upstreams := []UpstreamOutput{
		{ModuleName: "zeta-vpc", Layer: "global", OutputKey: "vpc_id"},
		{ModuleName: "alpha-vpc", Layer: "global", OutputKey: "vpc_id"},
	}

	t.Run("ambiguous output picks the alphabetically-first module", func(t *testing.T) {
		got := SuggestDependencies("ecs", vars, nil, upstreams)
		require.Len(t, got, 1)
		assert.Equal(t, "alpha-vpc", got[0].DependsOnModule)
	})

	t.Run("same inputs in any order yield identical suggestions", func(t *testing.T) {
		got := SuggestDependencies("ecs", vars, nil, upstreams)
		gotReordered := SuggestDependencies("ecs", vars, nil, []UpstreamOutput{upstreams[1], upstreams[0]})
		assert.True(t, reflect.DeepEqual(got, gotReordered),
			"suggestions must be deterministic: %+v vs %+v", got, gotReordered)
	})
}
