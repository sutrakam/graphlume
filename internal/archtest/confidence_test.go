package archtest

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"golang.org/x/tools/go/ast/astutil"
	"golang.org/x/tools/go/packages"
)

// Rule 4: an inferred binding is high only when one candidate was left.
//
// In internal/resolve/infer a binding is a candidate{entry, confidence,
// reason} literal. The rule flags a literal whose entry is an element of a
// group (X[i]) and whose confidence is model.ConfidenceHigh, or is not a
// constant and so may be high, unless the literal sits where len(X) == 1
// holds: inside `if len(X) == 1 && ...`, under `case 1:` of
// `switch len(X)`, or after `if len(X) != 1 || ... { return ... }` in an
// enclosing block.
//
// Entries that are not an element of a group are the result of a choice that
// ran: firstDeclaration returns one only when every entry is the same
// definition, preferByArity and chooseOverload return the one the argument
// count selects. Those are not flagged. Static checking is precise enough
// here because the infer package indexes a group directly at every place it
// takes "the one" of it; a group narrowed through a helper is that helper's
// choice, and the helpers are among the cases above.

const inferPkg = modulePath + "/internal/resolve/infer"
const modelPkg = modulePath + "/pkg/model"

var confidenceAllow = allowList{}

func confidenceRule(pkgs []*packages.Package, pkgPath string) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if p.PkgPath != pkgPath {
			return
		}
		high := highConstant(p.Types)
		if high == nil {
			return
		}
		info := p.TypesInfo
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !isCandidate(info.TypeOf(lit)) {
				return true
			}
			entry, conf := candidateFields(lit)
			if entry == nil || conf == nil {
				return true
			}
			if tv := info.Types[conf]; tv.Value != nil && !constant.Compare(tv.Value, token.EQL, high) {
				return true
			}
			idx, ok := ast.Unparen(entry).(*ast.IndexExpr)
			if !ok {
				return true
			}
			if _, isSlice := info.TypeOf(idx.X).Underlying().(*types.Slice); !isSlice {
				return true
			}
			group := types.ExprString(idx.X)
			path, _ := astutil.PathEnclosingInterval(file, lit.Pos(), lit.End())
			if guardedSingle(path, group) {
				return true
			}
			out = append(out, finding{
				pos: p.Fset.Position(lit.Pos()),
				key: placeKey(p, file, lit.Pos()),
				msg: "binds " + types.ExprString(entry) + " with a confidence that may be high where len(" + group + ") == 1 is not established",
			})
			return true
		})
	})
	return out
}

// highConstant is the value of model.ConfidenceHigh as pkg sees it.
func highConstant(pkg *types.Package) constant.Value {
	for _, imp := range pkg.Imports() {
		if imp.Path() == modelPkg {
			if c, ok := imp.Scope().Lookup("ConfidenceHigh").(*types.Const); ok {
				return c.Val()
			}
		}
	}
	return nil
}

func isCandidate(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Name() == "candidate"
}

// candidateFields returns the entry and confidence of a candidate literal,
// written positionally or with keys.
func candidateFields(lit *ast.CompositeLit) (entry, conf ast.Expr) {
	for i, el := range lit.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			switch k, _ := kv.Key.(*ast.Ident); {
			case k == nil:
			case k.Name == "entry":
				entry = kv.Value
			case k.Name == "confidence":
				conf = kv.Value
			}
			continue
		}
		switch i {
		case 0:
			entry = el
		case 1:
			conf = el
		}
	}
	return entry, conf
}

// guardedSingle reports whether some enclosing statement on path establishes
// len(group) == 1 for the node path starts at.
func guardedSingle(path []ast.Node, group string) bool {
	for i := 1; i < len(path); i++ {
		switch s := path[i].(type) {
		case *ast.IfStmt:
			if path[i-1] == s.Body && condHasLenOne(s.Cond, group) {
				return true
			}
		case *ast.CaseClause:
			if i+2 < len(path) {
				if sw, ok := path[i+2].(*ast.SwitchStmt); ok && isLenOf(sw.Tag, group) {
					for _, e := range s.List {
						if lit, ok := e.(*ast.BasicLit); ok && lit.Value == "1" {
							return true
						}
					}
				}
			}
		case *ast.BlockStmt:
			for _, st := range s.List {
				if st == path[i-1] {
					break
				}
				if returnsUnlessSingle(st, group) {
					return true
				}
			}
		case *ast.FuncDecl, *ast.FuncLit:
			return false
		}
	}
	return false
}

// returnsUnlessSingle reports whether st is `if len(group) != 1 || ... {
// ...; return }` with no else: past it, len(group) == 1.
func returnsUnlessSingle(st ast.Stmt, group string) bool {
	s, ok := st.(*ast.IfStmt)
	if !ok || s.Else != nil || s.Init != nil || len(s.Body.List) == 0 {
		return false
	}
	if _, ok := s.Body.List[len(s.Body.List)-1].(*ast.ReturnStmt); !ok {
		return false
	}
	return condHasLenNotOne(s.Cond, group)
}

// condHasLenNotOne reports whether cond is, or is a disjunction containing,
// len(group) != 1.
func condHasLenNotOne(cond ast.Expr, group string) bool {
	b, ok := ast.Unparen(cond).(*ast.BinaryExpr)
	if !ok {
		return false
	}
	switch b.Op {
	case token.LOR:
		return condHasLenNotOne(b.X, group) || condHasLenNotOne(b.Y, group)
	case token.NEQ:
		return (isLenOf(b.X, group) && isOne(b.Y)) || (isLenOf(b.Y, group) && isOne(b.X))
	}
	return false
}

func isOne(e ast.Expr) bool {
	l, ok := ast.Unparen(e).(*ast.BasicLit)
	return ok && l.Value == "1"
}

// condHasLenOne reports whether cond is, or is a conjunction containing,
// len(group) == 1.
func condHasLenOne(cond ast.Expr, group string) bool {
	b, ok := ast.Unparen(cond).(*ast.BinaryExpr)
	if !ok {
		return false
	}
	switch b.Op {
	case token.LAND:
		return condHasLenOne(b.X, group) || condHasLenOne(b.Y, group)
	case token.EQL:
		return (isLenOf(b.X, group) && isOne(b.Y)) || (isLenOf(b.Y, group) && isOne(b.X))
	}
	return false
}

func isLenOf(e ast.Expr, group string) bool {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	id, ok := call.Fun.(*ast.Ident)
	return ok && id.Name == "len" && strings.TrimSpace(types.ExprString(call.Args[0])) == group
}

func TestHighBindingsHaveOneCandidate(t *testing.T) {
	confidenceAllow.check(t, confidenceRule(loadModule(t), inferPkg))
}

func TestConfidenceRuleCatchesPlantedGuesses(t *testing.T) {
	pkgs := loadFixture(t, "confidence")
	wantFindings(t, pkgs, confidenceRule(pkgs, pkgs[0].PkgPath))
}
