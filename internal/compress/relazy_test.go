package compress

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
)

// TestNoEagerRegexps: a package-level regexp.MustCompile runs in every
// process at start, including each hook call. Use relazy.New.
func TestNoEagerRegexps(t *testing.T) {
	des, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := gotoken.NewFileSet()
	for _, de := range des {
		n := de.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, n, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != gotoken.VAR {
				continue
			}
			ast.Inspect(g, func(x ast.Node) bool {
				if _, isFunc := x.(*ast.FuncLit); isFunc {
					return false // compiled when the function runs
				}
				if c, ok := x.(*ast.CallExpr); ok {
					if s, ok := c.Fun.(*ast.SelectorExpr); ok {
						if id, ok := s.X.(*ast.Ident); ok && id.Name == "regexp" && (s.Sel.Name == "MustCompile" || s.Sel.Name == "MustCompilePOSIX") {
							t.Errorf("%s: package-level regexp.%s; use relazy.New", fset.Position(c.Pos()), s.Sel.Name)
						}
					}
				}
				return true
			})
		}
	}
	if err := relazy.CompileAll(); err != nil {
		t.Fatal(err)
	}
}
