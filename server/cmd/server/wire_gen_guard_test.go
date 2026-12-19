package main

// wire_gen_guard_test.go pins the wiring that is written by hand. wire cannot
// generate wire_gen.go at the moment (mvp-close-out task 5.3a: bindings are
// missing), so the file is maintained by hand, and a regeneration that
// succeeds one day would silently drop every setter call wire does not know
// about. Each entry below is a collaborator a feature depends on; a setter
// added by hand goes on this list.
//
// Regenerated files are not linted (.golangci.yml excludes wire_gen.go), so
// this test is the only thing standing between a regeneration and a server
// that starts without destroy, inventory collection or secret sealing.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
)

// handWiredCalls are the calls wire_gen.go must contain, by feature, in
// their fully qualified form (receiver variable and method): two setters
// share a name, and matching the method alone would not notice one of them
// disappearing.
var handWiredCalls = map[string]string{
	// W17: destroy from the resource page
	"lifecycleHandler.SetDestroyCollaborators": "destroy collaborators (W17)",
	// D48: inventory collection in the reconciling stage
	"pipeline.SetInventoryCollector": "inventory collector (D48)",
	// D51: sealing on CreateRequest, unsealing at plan time
	"lifecycleHandler.SetSecretBox":     "secret box on the lifecycle handler (D51)",
	"orchestratorResolver.SetSecretBox": "secret box on the resolver (D51)",
	"secrets.NewBox":                    "secret box construction (D51)",
}

func TestWireGen_KeepsHandWrittenWiring(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "wire_gen.go", nil, 0)
	assert.NoError(t, err, "wire_gen.go must parse")
	if err != nil {
		return
	}

	called := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		called[sel.Sel.Name] = true
		if id, ok := sel.X.(*ast.Ident); ok {
			called[id.Name+"."+sel.Sel.Name] = true
		}
		return true
	})

	for want, feature := range handWiredCalls {
		assert.True(t, called[want],
			"wire_gen.go no longer wires the %s (%s); a hand-written call was lost, probably to a regeneration",
			feature, want)
	}
}
