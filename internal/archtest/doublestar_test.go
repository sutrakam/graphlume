package archtest

import (
	"go/ast"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 13: no recursive "**" matcher.
//
// A glob that spans directories with "**" is matched in many places, and
// every such glob is repository content: an ignore file, an architecture
// rule, a workspace manifest. Matching it by recursion (try every way to share
// the path among the "**" segments) costs time exponential in their number,
// so a committed file with forty of them hangs an index. internal/globmatch
// holds the one linear matcher; this rule flags any other function that
// compares a value with the constant "**" and calls itself, directly or, for
// a function literal bound to a variable, through that variable.
//
// A recursion that only walks a bounded directory tree (it expands a glob
// against the file system, with its own visit cap) may be allow-listed with
// the bound that holds it.

var doubleStarAllow = allowList{
	"internal/indexer.expandWorkspaceDirs": "expands a workspace glob against the file system, not a matcher: each \"**\" descends at most maxWorkspaceDepth levels and the whole expansion stops after maxWorkspaceDirs directories",
}

// globmatchPkg is the one package allowed to implement "**".
const globmatchPkg = modulePath + "/internal/globmatch"

func doubleStarRule(pkgs []*packages.Package) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if p.PkgPath == globmatchPkg {
			return
		}
		info := p.TypesInfo
		add := func(pos token.Pos, name string) {
			out = append(out, finding{
				pos: p.Fset.Position(pos),
				key: placeKey(p, file, pos),
				msg: name + " matches \"**\" by calling itself, which costs time exponential in the glob; use internal/globmatch",
			})
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if x.Body == nil {
					return true
				}
				self, _ := info.Defs[x.Name].(*types.Func)
				if self != nil && comparesDoubleStar(info, x.Body) && callsObject(info, x.Body, self) {
					add(x.Name.Pos(), x.Name.Name)
				}
			case *ast.AssignStmt:
				for i, rhs := range x.Rhs {
					lit, ok := ast.Unparen(rhs).(*ast.FuncLit)
					if !ok || i >= len(x.Lhs) {
						continue
					}
					id, ok := ast.Unparen(x.Lhs[i]).(*ast.Ident)
					if !ok {
						continue
					}
					obj := info.ObjectOf(id)
					if obj != nil && comparesDoubleStar(info, lit.Body) && callsObject(info, lit.Body, obj) {
						add(lit.Pos(), id.Name)
					}
				}
			}
			return true
		})
	})
	return out
}

// comparesDoubleStar reports whether body compares something with the
// constant "**", in an == or != or as a switch case.
func comparesDoubleStar(info *types.Info, body ast.Node) bool {
	isStar := func(e ast.Expr) bool {
		s, ok := constString(info, e)
		return ok && s == "**"
	}
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if (x.Op == token.EQL || x.Op == token.NEQ) && (isStar(x.X) || isStar(x.Y)) {
				found = true
			}
		case *ast.CaseClause:
			for _, e := range x.List {
				if isStar(e) {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// callsObject reports whether body calls the function or variable obj.
func callsObject(info *types.Info, body ast.Node, obj types.Object) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var id *ast.Ident
		switch f := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			id = f
		case *ast.SelectorExpr:
			id = f.Sel
		}
		if id != nil {
			if used := info.Uses[id]; used == obj {
				found = true
			} else if fn, ok := used.(*types.Func); ok && fn.Origin() == obj {
				found = true
			}
		}
		return !found
	})
	return found
}

func TestArchNoRecursiveDoubleStar(t *testing.T) {
	doubleStarAllow.check(t, doubleStarRule(loadModule(t)))
}

func TestDoubleStarRuleCatchesPlantedMatchers(t *testing.T) {
	pkgs := loadFixture(t, "doublestar")
	wantFindings(t, pkgs, doubleStarRule(pkgs))
}
