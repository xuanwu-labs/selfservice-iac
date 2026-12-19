package registry

import "sort"

// UpstreamOutput is one output key exposed by an already-registered module —
// the lookup table behind registration-time dependency suggestions.
type UpstreamOutput struct {
	ModuleName string
	Layer      string
	OutputKey  string
}

// SuggestDependencies proposes cross-module dependency declarations for a
// freshly-registered module by name-matching its variables against the
// outputs of every OTHER registered module (convention over configuration:
// vswitch's vpc_id ← vpc's vpc_id). The operator confirms or edits the
// proposals in the UI before they become module_dependencies rows — the
// platform never silently wires cross-module state.
//
// Determinism: when several modules expose the same output key the
// alphabetically-first module wins, so the same registry state always yields
// the same suggestions.
func SuggestDependencies(
	selfModule string,
	vars []ContractVariable,
	alreadyDeclared map[string]bool,
	upstreams []UpstreamOutput,
) []ModuleDependencyInput {
	// Index output keys → candidate upstreams, self excluded, sorted stable.
	byKey := make(map[string][]UpstreamOutput)
	for _, u := range upstreams {
		if u.ModuleName == "" || u.OutputKey == "" || u.ModuleName == selfModule {
			continue
		}
		byKey[u.OutputKey] = append(byKey[u.OutputKey], u)
	}
	for _, cands := range byKey {
		sort.Slice(cands, func(i, j int) bool { return cands[i].ModuleName < cands[j].ModuleName })
	}

	out := make([]ModuleDependencyInput, 0)
	for _, v := range vars {
		if alreadyDeclared[v.Name] {
			continue
		}
		cands, ok := byKey[v.Name]
		if !ok {
			continue
		}
		c := cands[0]
		out = append(out, ModuleDependencyInput{
			VariableName:    v.Name,
			DependsOnLayer:  c.Layer,
			DependsOnModule: c.ModuleName,
			OutputKey:       c.OutputKey,
			Required:        v.Required,
			Description:     "注册时按变量名与上游输出同名匹配的自动建议，请确认后保存",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].VariableName < out[j].VariableName })
	return out
}
