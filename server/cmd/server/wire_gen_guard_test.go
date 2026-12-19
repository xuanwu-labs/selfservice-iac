package main

// wire_gen_guard_test.go pins the wiring that wire cannot express as plain
// constructor calls: setter-based collaborators (destroy path, inventory
// collection, secret boxes) and the audit handler registration on the event
// bus. These are expressed as composition-root providers in wire.go; wire
// generation then emits calls to those providers into wire_gen.go. A
// regeneration is only safe while both halves stay in place:
//
//   - wire.go must keep calling the setters / Register inside its providers
//     (a refactor that "cleans them up" would silently drop the feature), and
//   - wire_gen.go must keep calling those providers (a regeneration whose
//     graph no longer needs them means the injector lost the dependency).
//
// Neither file is linted (wire_gen.go is excluded in .golangci.yml), so this
// test is the only thing standing between an innocuous-looking edit and a
// server that starts without destroy, inventory collection, secret sealing
// or audit rows.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wiringGuard names, per feature, the call wire.go must contain (in fully
// qualified receiver.method form — two setters share a name, so matching the
// method alone would not notice one of them disappearing) and the composition
// root provider wire_gen.go must call.
var wiringGuards = []struct {
	feature string
	wireGo  string // receiver.method (or pkg.Function) call required in wire.go
	wireGen string // provider (or function) identifier required in wire_gen.go
}{
	{
		feature: "destroy collaborators (W17)",
		wireGo:  "lifecycleHandler.SetDestroyCollaborators",
		wireGen: "provideLifecycleHandler",
	},
	{
		feature: "inventory collector (D48)",
		wireGo:  "pipeline.SetInventoryCollector",
		wireGen: "providePipeline",
	},
	{
		feature: "secret box on the lifecycle handler (D51)",
		wireGo:  "lifecycleHandler.SetSecretBox",
		wireGen: "provideLifecycleHandler",
	},
	{
		feature: "secret box on the resolver (D51)",
		wireGo:  "orchestratorResolver.SetSecretBox",
		wireGen: "provideResolver",
	},
	{
		feature: "secret box construction (D51)",
		wireGo:  "secrets.NewBox",
		wireGen: "secrets.NewBox",
	},
	{
		feature: "secret store with dev fallback key (W5)",
		wireGo:  "secrets.NewSecretStore",
		wireGen: "provideSecretStore",
	},
	{
		feature: "audit logger registered as event handler (D5)",
		wireGo:  "eventBus.Register",
		wireGen: "provideEventBus",
	},
}

// calledIn parses the named file and returns every receiver.method and
// pkg.function call selector it contains.
func calledIn(t *testing.T, name string) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, nil, 0)
	require.NoError(t, err, "%s must parse", name)

	called := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok {
			called[id.Name+"."+sel.Sel.Name] = true
		}
		return true
	})
	return called
}

// referencedIn parses the named file and returns every plain identifier it
// contains (calls, assignments, struct literal keys).
func referencedIn(t *testing.T, name string) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, nil, 0)
	require.NoError(t, err, "%s must parse", name)

	idents := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			idents[id.Name] = true
		}
		return true
	})
	return idents
}

func TestWiring_KeepsCompositionRootWiring(t *testing.T) {
	wireGoCalls := calledIn(t, "wire.go")
	wireGenRefs := referencedIn(t, "wire_gen.go")
	wireGenCalls := calledIn(t, "wire_gen.go")

	for _, guard := range wiringGuards {
		guard := guard
		t.Run(guard.feature, func(t *testing.T) {
			assert.True(t, wireGoCalls[guard.wireGo],
				"wire.go no longer wires the %s (%s); the composition-root provider lost the call",
				guard.feature, guard.wireGo)
			assert.True(t, wireGenRefs[guard.wireGen] || wireGenCalls[guard.wireGen],
				"wire_gen.go no longer calls %s; a regeneration dropped the %s from the injector",
				guard.wireGen, guard.feature)
		})
	}
}
