package registry

import (
	"strings"
	"testing"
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

func TestValidateDependencyDeclarations_AcceptsValid(t *testing.T) {
	errs := ValidateDependencyDeclarations(
		selfVars(), upstreams(), "vswitch",
		[]ModuleDependencyInput{{VariableName: "vpc_id", DependsOnModule: "vpc", OutputKey: "vpc_id", Required: true}})
	if len(errs) != 0 {
		t.Fatalf("valid declaration rejected: %v", errs)
	}
}

func TestValidateDependencyDeclarations_RejectsSelfReference(t *testing.T) {
	errs := ValidateDependencyDeclarations(
		selfVars(), upstreams(), "vpc",
		[]ModuleDependencyInput{{VariableName: "vpc_id", DependsOnModule: "vpc", OutputKey: "vpc_id"}})
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "自引用") {
		t.Fatalf("self-reference must be rejected with 自引用 message: %v", errs)
	}
}

func TestValidateDependencyDeclarations_RejectsUnknownVariable(t *testing.T) {
	errs := ValidateDependencyDeclarations(
		selfVars(), upstreams(), "vswitch",
		[]ModuleDependencyInput{{VariableName: "not_a_var", DependsOnModule: "vpc", OutputKey: "vpc_id"}})
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "not_a_var") {
		t.Fatalf("unknown variable must be rejected naming it: %v", errs)
	}
}

func TestValidateDependencyDeclarations_RejectsUnknownUpstreamModule(t *testing.T) {
	errs := ValidateDependencyDeclarations(
		selfVars(), upstreams(), "vswitch",
		[]ModuleDependencyInput{{VariableName: "vpc_id", DependsOnModule: "no-such-module", OutputKey: "vpc_id"}})
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "no-such-module") {
		t.Fatalf("unknown upstream module must be rejected naming it: %v", errs)
	}
}

func TestValidateDependencyDeclarations_RejectsUnknownOutputKey(t *testing.T) {
	errs := ValidateDependencyDeclarations(
		selfVars(), upstreams(), "vswitch",
		[]ModuleDependencyInput{{VariableName: "vpc_id", DependsOnModule: "vpc", OutputKey: "no_such_output"}})
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "no_such_output") {
		t.Fatalf("unknown output key must be rejected naming it: %v", errs)
	}
}
