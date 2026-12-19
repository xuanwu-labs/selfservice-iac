package connect

// provider_test.go pins step 4 of the Connect service extension guide
// (server/AGENTS.md): a new handler's constructor goes into
// api/connect/provider.go's ProviderSet. NewAdminHandler and
// NewEntitlementHandler were missing once, so wire_gen.go had to inline both
// by hand; the guide is only enforceable if "every constructor is registered"
// is an assertion.
//
// One exception is documented: NewLifecycleHandler is constructed by
// provideLifecycleHandler in cmd/server/wire.go, because its W17 destroy
// collaborators and D51 secret box are attached with setters that must
// survive wire generation — the generated injector can only express them
// through a composition-root provider. The test still enforces that the
// constructor is actually referenced in cmd/server/wire.go, so the exception
// cannot silently rot.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// handlerConstructors returns the sorted names of the New…Handler functions
// declared by this package's regular sources — the constructors the guide
// says must be wired.
func handlerConstructors(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	fset := token.NewFileSet()
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			if strings.HasPrefix(fn.Name.Name, "New") && strings.HasSuffix(fn.Name.Name, "Handler") {
				names = append(names, fn.Name.Name)
			}
		}
	}
	sort.Strings(names)
	require.NotEmpty(t, names, "no handler constructors found; the source layout changed")
	return names
}

// providerSetEntries returns the names listed in the ProviderSet's
// wire.NewSet call, as written in provider.go.
func providerSetEntries(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filepath.Join("provider.go"), nil, 0)
	require.NoError(t, err)
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if name.Name != "ProviderSet" || i >= len(vs.Values) {
					continue
				}
				call, ok := vs.Values[i].(*ast.CallExpr)
				require.True(t, ok, "ProviderSet must be a call")
				var entries []string
				for _, arg := range call.Args {
					switch a := arg.(type) {
					case *ast.Ident:
						entries = append(entries, a.Name)
					case *ast.SelectorExpr:
						entries = append(entries, a.Sel.Name)
					default:
						t.Fatalf("unsupported ProviderSet entry %T", arg)
					}
				}
				return entries
			}
		}
	}
	t.Fatal("ProviderSet not found in provider.go")
	return nil
}

// rootWiredHandlers lists handler constructors that are wired at the
// composition root (cmd/server/wire.go) instead of this package's
// ProviderSet, with the reason. Each entry must still be referenced in
// cmd/server/wire.go for the exception to hold.
var rootWiredHandlers = map[string]string{
	"NewLifecycleHandler": "provideLifecycleHandler attaches the W17 destroy collaborators and the D51 secret box via setters",
}

func TestProviderSetRegistersEveryHandlerConstructor(t *testing.T) {
	registered := providerSetEntries(t)
	wireGo, err := os.ReadFile(filepath.Join("..", "..", "cmd", "server", "wire.go"))
	require.NoError(t, err, "cmd/server/wire.go must be readable to verify root-wired handlers")

	for _, ctor := range handlerConstructors(t) {
		if reason, rootWired := rootWiredHandlers[ctor]; rootWired {
			assert.Contains(t, string(wireGo), ctor,
				"%s is root-wired (%s) but cmd/server/wire.go no longer references it; wire it here or re-register it in the ProviderSet",
				ctor, reason)
			continue
		}
		assert.Contains(t, registered, ctor,
			"%s is not in api/connect.ProviderSet; add it there (server/AGENTS.md, registering a handler, step 4)", ctor)
	}
}
