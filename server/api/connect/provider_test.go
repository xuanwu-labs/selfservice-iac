package connect

// provider_test.go pins step 4 of the Connect service extension guide
// (server/AGENTS.md): a new handler's constructor goes into
// api/connect/provider.go's ProviderSet. NewAdminHandler and
// NewEntitlementHandler were missing once, so wire_gen.go had to inline both
// by hand; the guide is only enforceable if "every constructor is registered"
// is an assertion.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nonTestGoFile keeps the package's regular sources only.
func nonTestGoFile(fi fs.FileInfo) bool {
	return !strings.HasSuffix(fi.Name(), "_test.go")
}

// handlerConstructors returns the sorted names of the New…Handler functions
// declared by this package's regular sources — the constructors the guide
// says must be wired.
func handlerConstructors(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", nonTestGoFile, 0)
	require.NoError(t, err)
	var names []string
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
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

func TestProviderSetRegistersEveryHandlerConstructor(t *testing.T) {
	registered := providerSetEntries(t)
	for _, ctor := range handlerConstructors(t) {
		assert.Contains(t, registered, ctor,
			"%s is not in api/connect.ProviderSet; add it there (server/AGENTS.md, registering a handler, step 4)", ctor)
	}
}
