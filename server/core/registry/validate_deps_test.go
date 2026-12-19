package registry

// Table-driven tests for ValidateDependencyDeclarations (pure governance
// function): valid declarations pass; unknown variables, self-references,
// unknown upstream modules and unknown output keys are each rejected with a
// reason naming the offending element.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func selfVars() []ContractVariable {
	return []ContractVariable{
		{Name: "vpc_id", Type: "string", Required: true},
		{Name: "cidr", Type: "string", Default: "10.0.0.0/8"},
	}
}

func upstreams() []UpstreamOutput {
	return []UpstreamOutput{
		{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"},
	}
}

func TestValidateDependencyDeclarations(t *testing.T) {
	tests := []struct {
		name        string
		selfModule  string
		deps        []ModuleDependencyInput
		wantErrs    int
		wantPresent string // substring the first rejection must name ("" = must pass)
	}{
		{
			name:       "accepts a valid declaration",
			selfModule: "vswitch",
			deps: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnModule: "vpc",
				OutputKey:       "vpc_id",
				Required:        true,
			}},
			wantErrs: 0,
		},
		{
			name:       "rejects self reference",
			selfModule: "vpc",
			deps: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnModule: "vpc",
				OutputKey:       "vpc_id",
			}},
			wantErrs:    1,
			wantPresent: "自引用",
		},
		{
			name:       "rejects unknown variable",
			selfModule: "vswitch",
			deps: []ModuleDependencyInput{{
				VariableName:    "not_a_var",
				DependsOnModule: "vpc",
				OutputKey:       "vpc_id",
			}},
			wantErrs:    1,
			wantPresent: "not_a_var",
		},
		{
			name:       "rejects unknown upstream module",
			selfModule: "vswitch",
			deps: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnModule: "no-such-module",
				OutputKey:       "vpc_id",
			}},
			wantErrs:    1,
			wantPresent: "no-such-module",
		},
		{
			name:       "rejects unknown output key",
			selfModule: "vswitch",
			deps: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnModule: "vpc",
				OutputKey:       "no_such_output",
			}},
			wantErrs:    1,
			wantPresent: "no_such_output",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := ValidateDependencyDeclarations(selfVars(), upstreams(), tt.selfModule, tt.deps)
			require.Len(t, errs, tt.wantErrs)
			if tt.wantPresent != "" {
				require.NotEmpty(t, errs)
				assert.Contains(t, errs[0].Error(), tt.wantPresent,
					"rejection must name the offending element")
			}
		})
	}
}
