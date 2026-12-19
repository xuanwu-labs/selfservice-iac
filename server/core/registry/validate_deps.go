package registry

import "fmt"

// ValidateDependencyDeclarations checks a batch of dependency declarations
// against the declaring module's contract and the registry's upstream output
// surface (W22 governance). Guards added after an E2E probe inserted a
// self-referencing row (vpc.vpc_id ← vpc) that would make the destroy gate
// treat a stack as its own downstream.
//
// Rules:
//   - variable_name must exist in the declaring module's contract
//   - depends_on_module must be a registered module other than itself (no
//     self-reference)
//   - output_key must be exposed by that upstream module
func ValidateDependencyDeclarations(
	selfVars []ContractVariable,
	upstreams []UpstreamOutput,
	selfModule string,
	deps []ModuleDependencyInput,
) []error {
	vars := make(map[string]bool, len(selfVars))
	for _, v := range selfVars {
		vars[v.Name] = true
	}
	// upstream module name → exposed output keys.
	outs := make(map[string]map[string]bool)
	for _, u := range upstreams {
		if outs[u.ModuleName] == nil {
			outs[u.ModuleName] = map[string]bool{}
		}
		outs[u.ModuleName][u.OutputKey] = true
	}

	var errs []error
	for _, d := range deps {
		if !vars[d.VariableName] {
			errs = append(errs, fmt.Errorf("变量 %q 不在本模块契约中，无法声明依赖", d.VariableName))
		}
		if d.DependsOnModule == selfModule {
			errs = append(errs, fmt.Errorf("依赖 %q 指向上游模块 %q：自引用不允许（模块不能依赖自身）", d.VariableName, d.DependsOnModule))
		}
		o, ok := outs[d.DependsOnModule]
		if !ok {
			errs = append(errs, fmt.Errorf("依赖 %q 的上游模块 %q 未注册（或尚未发布有效契约）", d.VariableName, d.DependsOnModule))
			continue
		}
		if !o[d.OutputKey] {
			errs = append(errs, fmt.Errorf("依赖 %q 的上游输出 %q 不存在（模块 %q 未暴露该输出）", d.VariableName, d.OutputKey, d.DependsOnModule))
		}
	}
	return errs
}
