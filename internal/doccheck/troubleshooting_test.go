package doccheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// doctorCheckIDs returns the id of every check doctor can report: the Name of
// each literal check{Name, Status, ...} in internal/cli's non-test sources.
// Names built at run time (inv.name) are not literals and are not listed; a
// new literal check is, so the doc has to cover it.
func doctorCheckIDs(t *testing.T) []string {
	t.Helper()
	dir := filepath.Join("..", "cli")
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			if id, ok := lit.Type.(*ast.Ident); lit.Type != nil && (!ok || id.Name != "check") {
				return true
			}
			var name string
			hasStatus := false
			for _, e := range lit.Elts {
				kv, ok := e.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, _ := kv.Key.(*ast.Ident)
				if key == nil {
					continue
				}
				switch key.Name {
				case "Status":
					hasStatus = true
				case "Name":
					if bl, ok := kv.Value.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						name, _ = strconv.Unquote(bl.Value)
					}
				}
			}
			if name != "" && hasStatus {
				seen[name] = true
			}
			return true
		})
	}
	var ids []string
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// TestTroubleshootingCoversDoctorChecks holds docs/troubleshooting.md to the
// doctor report: every check id is named there (in backticks), so a reader
// who sees a warn or fail finds its symptom, cause and fix.
func TestTroubleshootingCoversDoctorChecks(t *testing.T) {
	ids := doctorCheckIDs(t)
	if len(ids) < 10 {
		t.Fatalf("found only %d doctor check ids; the parser is missing checks: %v", len(ids), ids)
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "troubleshooting.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, id := range ids {
		if !strings.Contains(doc, "`"+id+"`") {
			t.Errorf("docs/troubleshooting.md has no entry for doctor check %q", id)
		}
	}
}
