package archtest

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 12: an edge is marked exact only where a line-level match is held.
//
// `exact` says a compiler placed both ends of the edge. A compiler reports
// positions; the edge's endpoints are this index's symbols, joined to those
// positions by symbol identity or by line and name (attrib.Match.Direct). A
// join by name alone, or to the enclosing definition, is not a proof, and the
// SCIP importer and the LSP bridge downgrade such edges (provenOnlyIfDirect,
// attrib.Confidence). So the places that may write `exact` into an edge are
// few, and each one must hold the occurrence's file and line when it does.
// The rule flags, everywhere in the module except pkg/model and maintainer
// tools:
//
//   - a model.Edge literal whose Confidence is the constant
//     model.ConfidenceExact;
//   - an assignment of that constant to the Confidence field of a
//     model.Edge (e.Confidence, edges[i].Confidence);
//   - a return of that constant from a function whose results include both a
//     model.Confidence and a model.SourceType: a helper that grades a
//     producer's edges, whose answer an edge then carries.
//
// Each place must be on the allow-list with the reason its edge is placed at
// a line: which occurrence it holds and what downgrades a weaker join. Rule 4
// (confidence_test.go) is the heuristic resolver's counterpart: `high` there
// only with one candidate; `exact` is never written by the resolver at all,
// which this rule enforces by not listing it. Symbols marked exact are not
// edges and are not covered; the runtime law that exact implies a compiler
// source is model.Edge.Validate's and tests/architecture's.

var exactEdgeAllow = allowList{
	"internal/resolve/scip.Relation.Edge": "the one SCIP edge constructor: Evidence is the occurrence's file and range, endpoints are joined by FQN; scipimport then downgrades every join that is not Direct (provenOnlyIfDirect)",
	"internal/pipeline.CarryGoProof":      "carries a go/types edge across an edit only when both endpoints keep their key and signature and the call line maps through registry.LineMap to a line in the new text",
	"internal/lsp.answerTrust":            "grades a type-checked server's answer; the bridge's grade then downgrades several candidates and every non-Direct attrib.Match before the edge is written",
}

func exactEdgeRule(pkgs []*packages.Package) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if p.PkgPath == modelPkg || maintainerTool(p) {
			return
		}
		exact := modelConstant(p.Types, "ConfidenceExact")
		if exact == nil {
			return
		}
		info := p.TypesInfo
		isExact := func(e ast.Expr) bool {
			tv := info.Types[e]
			return tv.Value != nil && tv.Value.Kind() == constant.String && constant.Compare(tv.Value, token.EQL, exact)
		}
		add := func(n ast.Node, msg string) {
			out = append(out, finding{pos: p.Fset.Position(n.Pos()), key: placeKey(p, file, n.Pos()), msg: msg + "; exact needs the occurrence's file and line in hand, and an allow-list entry saying which"})
		}
		var results []*types.Tuple // the enclosing functions' results, innermost last
		var visit func(n ast.Node) bool
		visit = func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if x.Body == nil {
					return false
				}
				results = append(results, funcResults(info, x.Name))
				ast.Inspect(x.Body, visit)
				results = results[:len(results)-1]
				return false
			case *ast.FuncLit:
				sig, _ := info.TypeOf(x).(*types.Signature)
				var r *types.Tuple
				if sig != nil {
					r = sig.Results()
				}
				results = append(results, r)
				ast.Inspect(x.Body, visit)
				results = results[:len(results)-1]
				return false
			case *ast.CompositeLit:
				if !isNamed(info.TypeOf(x), modelPkg, "Edge") {
					return true
				}
				for _, el := range x.Elts {
					if kv, ok := el.(*ast.KeyValueExpr); ok {
						if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Confidence" && isExact(kv.Value) {
							add(x, "builds a model.Edge marked exact")
						}
					}
				}
			case *ast.AssignStmt:
				if len(x.Lhs) != len(x.Rhs) {
					return true
				}
				for i, l := range x.Lhs {
					sel, ok := ast.Unparen(l).(*ast.SelectorExpr)
					if ok && sel.Sel.Name == "Confidence" && isNamed(info.TypeOf(sel.X), modelPkg, "Edge") && isExact(x.Rhs[i]) {
						add(x, "marks a model.Edge exact")
					}
				}
			case *ast.ReturnStmt:
				if len(results) == 0 || !gradesEdges(results[len(results)-1]) {
					return true
				}
				for _, r := range x.Results {
					if isExact(r) {
						add(x, "returns exact from an edge-grading helper")
					}
				}
			}
			return true
		}
		ast.Inspect(file, visit)
	})
	return out
}

func funcResults(info *types.Info, name *ast.Ident) *types.Tuple {
	f, ok := info.Defs[name].(*types.Func)
	if !ok {
		return nil
	}
	return f.Type().(*types.Signature).Results()
}

// gradesEdges reports whether results hold both a model.Confidence and a
// model.SourceType.
func gradesEdges(results *types.Tuple) bool {
	if results == nil {
		return false
	}
	var conf, src bool
	for i := 0; i < results.Len(); i++ {
		t := results.At(i).Type()
		conf = conf || isNamed(t, modelPkg, "Confidence")
		src = src || isNamed(t, modelPkg, "SourceType")
	}
	return conf && src
}

// modelConstant is the value of model.<name> as pkg sees it, or nil when pkg
// does not import the model.
func modelConstant(pkg *types.Package, name string) constant.Value {
	if pkg == nil {
		return nil
	}
	for _, imp := range pkg.Imports() {
		if imp.Path() == modelPkg {
			if c, ok := imp.Scope().Lookup(name).(*types.Const); ok {
				return c.Val()
			}
		}
	}
	return nil
}

func TestExactEdgesHoldALineMatch(t *testing.T) {
	exactEdgeAllow.check(t, exactEdgeRule(loadModule(t)))
}

func TestExactEdgeRuleCatchesPlantedEdges(t *testing.T) {
	pkgs := loadFixture(t, "exactedge")
	wantFindings(t, pkgs, exactEdgeRule(pkgs))
}
