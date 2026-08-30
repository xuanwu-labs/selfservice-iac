package registry

import (
	"reflect"
	"testing"
)

func TestSuggestDependencies_NameMatch(t *testing.T) {
	vars := []ContractVariable{
		{Name: "vpc_id", Type: "string", Required: true},
		{Name: "cidr", Type: "string", Default: "172.31.0.0/16"},
	}
	upstreams := []UpstreamOutput{
		{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"},
	}
	got := SuggestDependencies("vswitch", vars, nil, upstreams)
	want := []ModuleDependencyInput{
		{VariableName: "vpc_id", DependsOnLayer: "global", DependsOnModule: "vpc", OutputKey: "vpc_id", Required: true,
			Description: "注册时按变量名与上游输出同名匹配的自动建议，请确认后保存"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestSuggestDependencies_DefaultVarNotRequired(t *testing.T) {
	vars := []ContractVariable{{Name: "vpc_id", Type: "string", Default: ""}}
	got := SuggestDependencies("vswitch", vars, nil, []UpstreamOutput{{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"}})
	if len(got) != 1 || got[0].Required {
		t.Fatalf("default-valued var must not be required: %+v", got)
	}
}

func TestSuggestDependencies_SkipsDeclaredAndSelf(t *testing.T) {
	vars := []ContractVariable{
		{Name: "vpc_id", Required: true},
		{Name: "vswitch_id", Required: true},
	}
	declared := map[string]bool{"vpc_id": true}
	upstreams := []UpstreamOutput{
		{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"},
		{ModuleName: "vswitch", Layer: "global", OutputKey: "vswitch_id"},
	}
	got := SuggestDependencies("vswitch", vars, declared, upstreams)
	if len(got) != 0 {
		t.Fatalf("declared var and self-module output must be skipped: %+v", got)
	}
}

func TestSuggestDependencies_NoMatch(t *testing.T) {
	got := SuggestDependencies("vpc", []ContractVariable{{Name: "cidr", Required: true}}, nil,
		[]UpstreamOutput{{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"}})
	if len(got) != 0 {
		t.Fatalf("expected no suggestions, got %+v", got)
	}
}

func TestSuggestDependencies_AmbiguousPicksDeterministic(t *testing.T) {
	vars := []ContractVariable{{Name: "vpc_id", Required: true}}
	upstreams := []UpstreamOutput{
		{ModuleName: "zeta-vpc", Layer: "global", OutputKey: "vpc_id"},
		{ModuleName: "alpha-vpc", Layer: "global", OutputKey: "vpc_id"},
	}
	got := SuggestDependencies("ecs", vars, nil, upstreams)
	if len(got) != 1 || got[0].DependsOnModule != "alpha-vpc" {
		t.Fatalf("ambiguous output must pick alphabetically-first module deterministically: %+v", got)
	}
	// Same input, same order of result regardless of slice order.
	upstreams2 := []UpstreamOutput{upstreams[1], upstreams[0]}
	got2 := SuggestDependencies("ecs", vars, nil, upstreams2)
	if !reflect.DeepEqual(got, got2) {
		t.Fatalf("suggestions must be deterministic: %+v vs %+v", got, got2)
	}
}
