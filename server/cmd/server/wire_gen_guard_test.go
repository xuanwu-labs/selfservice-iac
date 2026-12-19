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
//   - the injector in wire_gen.go must keep calling those providers (a
//     regeneration whose graph no longer needs them means the injector lost
//     the dependency).
//
// The second half looks at the calls InitializeApp makes and nothing else.
// wire copies every provider declaration of wire.go into wire_gen.go, so the
// provider's name is in that file whether or not the injector reaches it; a
// check that only looks for the name passes against a hand-inlined injector.
// TestWiringGuard_NoticesAHandInlinedHandler pins that.
//
// Neither file is linted (wire_gen.go is excluded in .golangci.yml), so this
// test is the only thing standing between an innocuous-looking edit and a
// server that starts without destroy, inventory collection or secret sealing.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wiringGuard names, per feature, the call wire.go must make (in fully
// qualified receiver.method form — two setters share a name, so matching the
// method alone would not notice one of them disappearing) and the call the
// generated injector must make.
type wiringGuard struct {
	feature string
	wireGo  string // receiver.method (or pkg.Function) wire.go must call; empty when there is none
	wireGen string // call InitializeApp in wire_gen.go must make
}

var wiringGuards = []wiringGuard{
	{
		feature: "lifecycle handler built at the composition root (W17, D51)",
		wireGo:  "connectapi.NewLifecycleHandler",
		wireGen: "provideLifecycleHandler",
	},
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
		// The constructor is registered in a ProviderSet, not called in
		// wire.go; what must survive is the injector calling it.
		feature: "secret box construction (D51)",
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

// callTargets returns every receiver.method and pkg.function that node calls.
// A selector that is not being called (a value, a ProviderSet entry) is not
// a call target.
func callTargets(node ast.Node) map[string]bool {
	called := map[string]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fun := call.Fun.(type) {
		case *ast.SelectorExpr:
			if id, ok := fun.X.(*ast.Ident); ok {
				called[id.Name+"."+fun.Sel.Name] = true
			}
		case *ast.Ident:
			called[fun.Name] = true
		}
		return true
	})
	return called
}

// parseFile parses the named Go file.
func parseFile(t *testing.T, name string) *ast.File {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, nil, 0)
	require.NoError(t, err, "%s must parse", name)
	return file
}

// funcDeclIn returns the declaration of the named function in the named file.
func funcDeclIn(t *testing.T, name, fn string) *ast.FuncDecl {
	t.Helper()
	for _, decl := range parseFile(t, name).Decls {
		decl, ok := decl.(*ast.FuncDecl)
		if !ok || decl.Name.Name != fn {
			continue
		}
		require.NotNil(t, decl.Body, "%s: %s has no body", name, fn)
		return decl
	}
	require.FailNow(t, "function not found", "%s does not declare %s", name, fn)
	return nil
}

// callsIn returns every call target in the named file.
func callsIn(t *testing.T, name string) map[string]bool {
	t.Helper()
	return callTargets(parseFile(t, name))
}

// callsInside returns every call target in the body of the named function of
// the named file. Calls made anywhere else in the file do not count.
func callsInside(t *testing.T, name, fn string) map[string]bool {
	t.Helper()
	return callTargets(funcDeclIn(t, name, fn).Body)
}

// injectorGaps returns the wireGen calls of every guard that the injector in
// the file at genPath does not make.
func injectorGaps(t *testing.T, genPath string) []string {
	t.Helper()
	injectorCalls := callsInside(t, genPath, "InitializeApp")
	var gaps []string
	for _, guard := range wiringGuards {
		if !injectorCalls[guard.wireGen] {
			gaps = append(gaps, guard.wireGen)
		}
	}
	return gaps
}

func TestWiring_KeepsCompositionRootWiring(t *testing.T) {
	wireGoCalls := callsIn(t, "wire.go")
	injectorCalls := callsInside(t, "wire_gen.go", "InitializeApp")

	for _, guard := range wiringGuards {
		t.Run(guard.feature, func(t *testing.T) {
			if guard.wireGo != "" {
				assert.True(t, wireGoCalls[guard.wireGo],
					"wire.go no longer calls %s; the composition-root provider lost the %s",
					guard.wireGo, guard.feature)
			}
			assert.True(t, injectorCalls[guard.wireGen],
				"the injector in wire_gen.go no longer calls %s; a regeneration dropped the %s from InitializeApp",
				guard.wireGen, guard.feature)
		})
	}
}

// TestWiringGuard_NoticesAHandInlinedHandler is the regression test for the
// guard's second half. Replacing the provider call with a hand-inlined
// construction leaves every provider declaration in wire_gen.go, so a guard
// that looks for names anywhere in the file stays green; the injector,
// however, no longer makes the call and the guard must say so.
func TestWiringGuard_NoticesAHandInlinedHandler(t *testing.T) {
	original, err := os.ReadFile("wire_gen.go")
	require.NoError(t, err)

	const providerCall = "lifecycleHandler := provideLifecycleHandler(pool, pipeline, approvalService, planApplyRunner, lifecycleRepo, resolver, box)"
	const inlined = "lifecycleHandler := connect.NewLifecycleHandler(pool, pipeline, approvalService)"
	source := string(original)
	require.True(t, strings.Contains(source, providerCall),
		"the injector call changed shape; update the mutation in this test")
	mutated := strings.Replace(source, providerCall, inlined, 1)
	path := filepath.Join(t.TempDir(), "wire_gen.go")
	require.NoError(t, os.WriteFile(path, []byte(mutated), 0o600))

	gaps := injectorGaps(t, path)
	assert.Contains(t, gaps, "provideLifecycleHandler")
	assert.NotContains(t, gaps, "providePipeline")
}

func TestCallsInside_CountsOnlyCallsInsideTheFunction(t *testing.T) {
	src := `package main

func provideThing() int { return 1 }
func provideOther() int { return 2 }
func helper() { _ = provideOther() }

func InitializeApp() int {
	box := provideThing()
	box.Seal()
	_ = pkg.NewBar
	return 0
}
`
	path := filepath.Join(t.TempDir(), "sample.go")
	require.NoError(t, os.WriteFile(path, []byte(src), 0o600))

	tests := []struct {
		name string
		call string
		want bool
	}{
		{name: "call inside the function", call: "provideThing", want: true},
		{name: "method call inside the function", call: "box.Seal", want: true},
		{name: "call made outside the function only", call: "provideOther", want: false},
		{name: "selector that is not a call", call: "pkg.NewBar", want: false},
		{name: "call that is not there", call: "secrets.NewBox", want: false},
	}
	called := callsInside(t, path, "InitializeApp")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, called[tt.call])
		})
	}
}
