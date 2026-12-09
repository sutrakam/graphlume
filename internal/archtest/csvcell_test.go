package archtest

import (
	"go/ast"
	"go/types"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/satyendrakumarsingh/graphlume/internal/csvcell"
)

// Rule 16: every CSV cell is written through internal/csvcell.
//
// A CSV cell that starts with =, +, -, @, a tab or a carriage return (or the
// full-width form of one of the four signs) is read as a formula by the
// spreadsheet that opens the file, and RFC 4180 quoting does not stop it.
// Cells are symbol names, paths and tool names, all of which a repository or
// a client chooses. The rule flags, outside internal/csvcell, every
// (*csv.Writer).Write whose row is not csvcell.Row(...) or a []string literal
// whose every element is csvcell.Safe(...) or a constant Safe leaves alone,
// and every (*csv.Writer).WriteAll, whose rows it cannot see.

var csvCellAllow = allowList{}

// csvcellPkg is the one package that writes raw cells.
const csvcellPkg = modulePath + "/internal/csvcell"

func csvCellRule(pkgs []*packages.Package) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		if p.PkgPath == csvcellPkg || maintainerTool(p) {
			return
		}
		info := p.TypesInfo
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			f := calledFunc(info, call)
			if !isCSVWriterMethod(f) {
				return true
			}
			if f.Name() == "Write" && len(call.Args) == 1 && safeCSVRow(info, call.Args[0]) {
				return true
			}
			out = append(out, finding{
				pos: p.Fset.Position(call.Pos()),
				key: placeKey(p, file, call.Pos()),
				msg: "csv.Writer." + f.Name() + " writes cells a spreadsheet may run as formulas; pass csvcell.Row(...) or wrap each cell in csvcell.Safe",
			})
			return true
		})
	})
	return out
}

// isCSVWriterMethod reports whether f is (*encoding/csv.Writer).Write or
// WriteAll.
func isCSVWriterMethod(f *types.Func) bool {
	if f == nil || f.Pkg() == nil || f.Pkg().Path() != "encoding/csv" {
		return false
	}
	sig, ok := f.Type().(*types.Signature)
	if !ok || sig.Recv() == nil || !isNamed(sig.Recv().Type(), "encoding/csv", "Writer") {
		return false
	}
	return f.Name() == "Write" || f.Name() == "WriteAll"
}

// safeCSVRow reports whether row is csvcell.Row(...) or a []string literal
// of csvcell.Safe calls and constants that Safe leaves unchanged.
func safeCSVRow(info *types.Info, row ast.Expr) bool {
	row = ast.Unparen(row)
	if call, ok := row.(*ast.CallExpr); ok {
		return isPkgFunc(calledFunc(info, call), csvcellPkg, "Row")
	}
	lit, ok := row.(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, e := range lit.Elts {
		if s, ok := constString(info, e); ok {
			if csvcell.Safe(s) != s {
				return false
			}
			continue
		}
		call, ok := ast.Unparen(e).(*ast.CallExpr)
		if !ok || !isPkgFunc(calledFunc(info, call), csvcellPkg, "Safe") {
			return false
		}
	}
	return true
}

func TestArchCSVWritesUseSafe(t *testing.T) {
	csvCellAllow.check(t, csvCellRule(loadModule(t)))
}

func TestCSVCellRuleCatchesPlantedWrites(t *testing.T) {
	pkgs := loadFixture(t, "csvcell")
	wantFindings(t, pkgs, csvCellRule(pkgs))
}
