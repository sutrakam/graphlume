package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

// The registry stores symbol signatures and docs only through an injected
// redactor and refuses them when none is installed (registry.ErrNoRedactor).
// The CLI is where that redactor is wired, so a refactor that drops the
// wiring would turn every index run into an error, or worse, if the
// fail-closed check were ever loosened, store credentials. This test pins it:
// internal/cli/registry_redactor.go must call
// registry.SetSymbolTextRedactor(security.RedactSymbolText) from init().
func TestCLIWiresSymbolRedactor(t *testing.T) {
	path := filepath.Join("..", "cli", "registry_redactor.go")
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if !wiresSymbolRedactor(f) {
		t.Fatalf("%s: init() does not call registry.SetSymbolTextRedactor(security.RedactSymbolText)", path)
	}
}

func wiresSymbolRedactor(f *ast.File) bool {
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || fd.Name.Name != "init" || fd.Body == nil {
			continue
		}
		found := false
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 || !isSelector(call.Fun, "registry", "SetSymbolTextRedactor") {
				return true
			}
			if isSelector(call.Args[0], "security", "RedactSymbolText") {
				found = true
			}
			return true
		})
		if found {
			return true
		}
	}
	return false
}

func isSelector(e ast.Expr, pkg, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

// TestWiresSymbolRedactorRuleMatches: the rule rejects a file that does not
// wire the redactor, so it cannot pass by matching nothing.
func TestWiresSymbolRedactorRuleMatches(t *testing.T) {
	src := `package cli
func init() { registry.SetSymbolTextRedactor(nil) }`
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	if wiresSymbolRedactor(f) {
		t.Fatal("a nil redactor was accepted as wiring")
	}
}
