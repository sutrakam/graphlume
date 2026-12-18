// Command oracle prints the compiler-verified call edges of a Go module.
//
// It type-checks every package of the module with go/types (through
// golang.org/x/tools/go/packages) and, for each call expression inside a
// function declared in the module, prints the callee the compiler bound it to
// when that callee is also declared in the module:
//
//	caller_file <TAB> caller_name <TAB> callee_file <TAB> callee_name <TAB> kind
//
// kind is "static" for a call the compiler binds to one function or concrete
// method, and "interface" for a call through an interface method, whose
// callee is the interface's method declaration. Calls through function values
// have no callee the compiler can name and are not printed. A call inside a
// function literal is attributed to the enclosing declared function.
//
// Names are bare (no receiver, no package), which is the form every tool under
// test can be reduced to; the file paths disambiguate.
//
//	go run ./scripts/bench-competitive/oracle -dir /path/to/module [-tests] [./pkg/...]
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

func main() {
	dir := flag.String("dir", ".", "module root")
	tests := flag.Bool("tests", true, "include _test.go files")
	flag.Parse()
	patterns := flag.Args()
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	root, err := filepath.Abs(*dir)
	if err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedSyntax | packages.NeedTypes |
			packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps,
		Dir:   root,
		Tests: *tests,
	}
	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	rel := func(fset *token.FileSet, pos token.Pos) string {
		if !pos.IsValid() {
			return ""
		}
		name := fset.Position(pos).Filename
		if real, err := filepath.EvalSymlinks(name); err == nil {
			name = real
		}
		r, err := filepath.Rel(root, name)
		if err != nil || strings.HasPrefix(r, "..") {
			return ""
		}
		return filepath.ToSlash(r)
	}
	edges := map[string]bool{}
	typeErrs := 0
	for _, p := range pkgs {
		typeErrs += len(p.Errors)
		for _, f := range p.Syntax {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				callerFile := rel(p.Fset, fd.Pos())
				if callerFile == "" {
					continue
				}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					var id *ast.Ident
					switch fun := ast.Unparen(call.Fun).(type) {
					case *ast.Ident:
						id = fun
					case *ast.SelectorExpr:
						id = fun.Sel
					case *ast.IndexExpr: // generic instantiation f[T](...)
						switch x := ast.Unparen(fun.X).(type) {
						case *ast.Ident:
							id = x
						case *ast.SelectorExpr:
							id = x.Sel
						}
					case *ast.IndexListExpr:
						switch x := ast.Unparen(fun.X).(type) {
						case *ast.Ident:
							id = x
						case *ast.SelectorExpr:
							id = x.Sel
						}
					}
					if id == nil {
						return true
					}
					fn, ok := p.TypesInfo.Uses[id].(*types.Func)
					if !ok {
						return true
					}
					fn = fn.Origin()
					calleeFile := rel(p.Fset, fn.Pos())
					if calleeFile == "" {
						return true
					}
					kind := "static"
					if sig, ok := fn.Type().(*types.Signature); ok && sig.Recv() != nil {
						if types.IsInterface(sig.Recv().Type()) {
							kind = "interface"
						}
					}
					edges[strings.Join([]string{callerFile, fd.Name.Name, calleeFile, fn.Name(), kind}, "\t")] = true
					return true
				})
			}
		}
	}
	out := make([]string, 0, len(edges))
	for e := range edges {
		out = append(out, e)
	}
	sort.Strings(out)
	for _, e := range out {
		fmt.Println(e)
	}
	fmt.Fprintf(os.Stderr, "oracle: %d packages, %d distinct call edges, %d package errors\n", len(pkgs), len(out), typeErrs)
}
