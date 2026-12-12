package archtest

import (
	"go/ast"
	"go/constant"
	"go/types"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 1: writes to the index go through the writer.
//
// A *store.DB embeds its reader pool (*sql.DB); its writer is reached with
// BeginWrite or Writer(). The rule flags, anywhere in the module:
//
//   - Begin, or BeginTx without a literal &sql.TxOptions{ReadOnly: true}, on
//     a *store.DB or on its embedded DB field;
//   - Exec or ExecContext on the same, when the statement is a constant that
//     writes (INSERT, UPDATE, DELETE, REPLACE, or DDL), or is not a constant
//     at all, so what it does cannot be read here;
//   - in package store, the same calls on a *sql.DB parameter: Migrate and
//     its helpers are handed the reader pool (db.DB) and must take the
//     writer with writerOf before they write;
//   - outside package store, a statement or transaction straight on
//     x.Writer(): while a write pass is open the writer connection refuses
//     it, and only BeginWrite, ExecWrite and ScanWrite wait for the pass.
//
// This replaces the line-based guard that internal/registry kept for itself,
// deps and multirepo (its cases are in testdata/writer) with one that finds a
// *store.DB by type in every package. internal/store/writer_discipline_test.go
// keeps the one check this cannot make: that Migrate looks the writer up.

const storePkg = modulePath + "/internal/store"

var writerAllow = allowList{
	"internal/store.applyOne":  "w is writerOf(db), the writer pool, as Migrate passes it",
	"internal/store.revertOne": "w is writerOf(db), the writer pool, as MigrateDown passes it",
	// Owned by another change in progress; reported, not edited here.
}

// writeSQL matches a statement that writes, after leading comments and space.
var writeSQL = regexp.MustCompile(`(?is)^\s*(?:(?:--[^\n]*\n|/\*.*?\*/)\s*)*(?:WITH\b.*?\)\s*)?(INSERT|UPDATE|DELETE|REPLACE|UPSERT|CREATE|DROP|ALTER)\b`)

func writerRule(pkgs []*packages.Package) []finding {
	var out []finding
	eachFile(pkgs, func(p *packages.Package, file *ast.File) {
		info := p.TypesInfo
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if !ok {
				return true
			}
			method := sel.Sel.Name
			if msg := onWriterPool(p, info, sel); msg != "" {
				out = append(out, finding{pos: p.Fset.Position(call.Pos()), key: placeKey(p, file, call.Pos()), msg: msg})
				return true
			}
			switch method {
			case "Begin", "BeginTx", "Exec", "ExecContext":
			default:
				return true
			}
			pool := readerPool(p, file, info, sel)
			if pool == "" {
				return true
			}
			msg := ""
			switch method {
			case "Begin":
				msg = "begins a transaction on " + pool + "; use BeginWrite"
			case "BeginTx":
				if len(call.Args) == 2 && readOnlyOptions(call.Args[1]) {
					return true
				}
				msg = "begins a transaction on " + pool + "; use BeginWrite, or pass &sql.TxOptions{ReadOnly: true}"
			case "Exec", "ExecContext":
				i := 0
				if method == "ExecContext" {
					i = 1
				}
				if i >= len(call.Args) {
					return true
				}
				tv := info.Types[call.Args[i]]
				if tv.Value != nil && tv.Value.Kind() == constant.String {
					if !writeSQL.MatchString(constant.StringVal(tv.Value)) {
						return true
					}
					msg = "writes on " + pool + "; use Writer()"
				} else {
					msg = "runs a statement this check cannot read on " + pool + "; use Writer() for a write"
				}
			}
			out = append(out, finding{pos: p.Fset.Position(call.Pos()), key: placeKey(p, file, call.Pos()), msg: msg})
			return true
		})
	})
	return out
}

// onWriterPool is the finding for x.Writer().M outside package store, where
// x is a *store.DB and M runs a statement or begins a transaction, or "".
func onWriterPool(p *packages.Package, info *types.Info, sel *ast.SelectorExpr) string {
	if p.PkgPath == storePkg {
		return ""
	}
	use := ""
	switch sel.Sel.Name {
	case "Begin", "BeginTx":
		use = "BeginWrite"
	case "Exec", "ExecContext":
		use = "ExecWrite"
	case "Query", "QueryContext", "QueryRow", "QueryRowContext", "Prepare", "PrepareContext":
		use = "ScanWrite, or the reader pool for a read"
	default:
		return ""
	}
	inner, ok := ast.Unparen(sel.X).(*ast.CallExpr)
	if !ok {
		return ""
	}
	fn, ok := ast.Unparen(inner.Fun).(*ast.SelectorExpr)
	if !ok || fn.Sel.Name != "Writer" {
		return ""
	}
	if s := info.Selections[fn]; s == nil || s.Kind() != types.MethodVal || !isNamed(s.Recv(), storePkg, "DB") {
		return ""
	}
	return "runs " + sel.Sel.Name + " straight on Writer(), which an open write pass refuses; use " + use
}

// readerPool names the reader pool sel is called on, or "" when it is not
// one: x.M where x is a *store.DB and M is promoted from its embedded
// *sql.DB, x.DB.M on the same, or, in package store, M on a *sql.DB
// parameter.
func readerPool(p *packages.Package, file *ast.File, info *types.Info, sel *ast.SelectorExpr) string {
	if s := info.Selections[sel]; s != nil && len(s.Index()) > 1 && isNamed(s.Recv(), storePkg, "DB") {
		return "the store's reader pool"
	}
	if inner, ok := ast.Unparen(sel.X).(*ast.SelectorExpr); ok && inner.Sel.Name == "DB" {
		if s := info.Selections[inner]; s != nil && s.Kind() == types.FieldVal && isNamed(s.Recv(), storePkg, "DB") {
			return "the store's reader pool (.DB)"
		}
	}
	if p.PkgPath != storePkg && !strings.HasSuffix(p.PkgPath, "/testdata/writer/store") {
		return ""
	}
	id, ok := ast.Unparen(sel.X).(*ast.Ident)
	if !ok {
		return ""
	}
	v, ok := info.Uses[id].(*types.Var)
	if !ok || !isNamed(v.Type(), "database/sql", "DB") || !isParam(file, v) {
		return ""
	}
	return "the *sql.DB parameter " + id.Name + " (the reader pool Migrate is handed)"
}

// isParam reports whether v is a parameter of a function declared in file.
func isParam(file *ast.File, v *types.Var) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if !ok || found {
			return !found
		}
		for _, f := range fd.Type.Params.List {
			for _, name := range f.Names {
				if name.Pos() == v.Pos() {
					found = true
				}
			}
		}
		return false
	})
	return found
}

// readOnlyOptions reports whether e is &sql.TxOptions{..., ReadOnly: true}.
func readOnlyOptions(e ast.Expr) bool {
	u, ok := ast.Unparen(e).(*ast.UnaryExpr)
	if !ok {
		return false
	}
	lit, ok := u.X.(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, el := range lit.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		k, _ := kv.Key.(*ast.Ident)
		v, _ := kv.Value.(*ast.Ident)
		if k != nil && v != nil && k.Name == "ReadOnly" && v.Name == "true" {
			return true
		}
	}
	return false
}

func TestWritesGoThroughTheWriter(t *testing.T) {
	writerAllow.check(t, writerRule(loadModule(t)))
}

func TestWriterRuleCatchesPlantedWrites(t *testing.T) {
	pkgs := loadFixture(t, "writer/...")
	wantFindings(t, pkgs, writerRule(pkgs))
}
