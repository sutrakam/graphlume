package store

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type capturedQuery struct {
	Site string `json:"site"`
	SQL  string `json:"sql"`
}

const planauditDir = "testdata/planaudit"

func loadCaptured(t *testing.T) []capturedQuery {
	t.Helper()
	f, err := os.Open(filepath.Join(planauditDir, "queries.jsonl"))
	if err != nil {
		t.Skipf("no captured queries (%v): run scripts/planaudit-capture.sh", err)
	}
	defer func() { _ = f.Close() }()
	var out []capturedQuery
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for sc.Scan() {
		var q capturedQuery
		if err := json.Unmarshal(sc.Bytes(), &q); err != nil {
			t.Fatalf("queries.jsonl: %v", err)
		}
		out = append(out, q)
	}
	return out
}

func planGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(planauditDir, name)
	if os.Getenv("GRAPHLUME_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(planauditDir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path) //nolint:gosec // G304: a fixed testdata name
	if err != nil {
		t.Fatalf("%v: run scripts/planaudit-capture.sh to create it", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from what the code now produces; if the change is intended, run with GRAPHLUME_UPDATE_GOLDEN=1 and review the diff.\n--- got\n%s", name, got)
	}
}

var (
	hintRe     = regexp.MustCompile(`INDEXED BY\s+(\w+)`)
	numberedRe = regexp.MustCompile(`\?(\d+)`)
	namedRe    = regexp.MustCompile(`[:@$]([A-Za-z_]\w*)`)
	fmtVerbRe  = regexp.MustCompile(`%[-+# 0]*[0-9]*[a-zA-Z]`)
)

// nullArgs binds NULL to every parameter of q, positional and named.
func nullArgs(q string) []any {
	n := 0
	for _, m := range numberedRe.FindAllStringSubmatch(q, -1) {
		if v, _ := strconv.Atoi(m[1]); v > n {
			n = v
		}
	}
	if n == 0 {
		n = strings.Count(q, "?")
	}
	args := make([]any, n)
	seen := map[string]bool{}
	for _, m := range namedRe.FindAllStringSubmatch(q, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			args = append(args, sql.Named(m[1], nil))
		}
	}
	return args
}

func explain(ctx context.Context, db *DB, q string) ([]string, error) {
	rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+q, nullArgs(q)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			return nil, err
		}
		out = append(out, detail)
	}
	return out, rows.Err()
}

// knownUnusedHints are hinted indexes a plan does not use, recorded for W2.
var knownUnusedHints = map[string]string{
	"registry.(*Registry).TruthCallSites idx_symbols_name": "W2: TruthCallSites shares the accuracy CTE prefix whose pairs/scored CTEs are unreferenced and elided by SQLite",
}

// TestIndexedByPlans plans every captured INDEXED BY query against a freshly
// migrated schema: the plan must use each hinted index, and the plans are
// pinned so a schema or SQLite change that moves one is seen.
func TestIndexedByPlans(t *testing.T) {
	qs := loadCaptured(t)
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var b strings.Builder
	for _, q := range qs {
		fmt.Fprintf(&b, "### %s\n%s\n", q.Site, q.SQL)
		plan, err := explain(ctx, db, q.SQL)
		if err != nil {
			if strings.Contains(err.Error(), "no such table") {
				fmt.Fprintf(&b, "  (needs a table its caller creates: %v)\n", err)
				continue
			}
			t.Errorf("%s: EXPLAIN QUERY PLAN failed: %v\n%s", q.Site, err, q.SQL)
			continue
		}
		for _, l := range plan {
			fmt.Fprintf(&b, "  %s\n", l)
		}
		for _, m := range hintRe.FindAllStringSubmatch(q.SQL, -1) {
			if !slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "INDEX "+m[1]) }) {
				if _, ok := knownUnusedHints[q.Site+" "+m[1]]; !ok {
					t.Errorf("%s: the plan does not use the hinted %s:\n  %s", q.Site, m[1], strings.Join(plan, "\n  "))
				}
			}
		}
	}
	planGolden(t, "plans.golden", b.String())
}

type hintSite struct {
	pos   string // internal/<path>:<line>
	index string // the hinted index, or <dynamic>
	text  string // the literal, normalized
}

// indexedBySites parses every non-test Go file under internal/ and returns
// each INDEXED BY in a string literal.
func indexedBySites(t *testing.T) []hintSite {
	t.Helper()
	root := filepath.Join("..")
	var out []hintSite
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || !strings.Contains(s, "INDEXED BY") {
				return true
			}
			pos := fmt.Sprintf("internal/%s:%d", filepath.ToSlash(rel), fset.Position(lit.Pos()).Line)
			names := hintRe.FindAllStringSubmatch(s, -1)
			if len(names) == 0 {
				out = append(out, hintSite{pos: pos, index: "<dynamic>", text: normalizeSQL(s)})
			}
			for _, m := range names {
				out = append(out, hintSite{pos: pos, index: m[1], text: normalizeSQL(s)})
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(out, func(a, b hintSite) int { return strings.Compare(a.pos+" "+a.index, b.pos+" "+b.index) })
	return out
}

// covered reports whether some captured query contains the literal: every
// piece of it between format verbs, at least 8 bytes long, in one query.
func covered(site hintSite, qs []capturedQuery) bool {
	var parts []string
	for _, p := range fmtVerbRe.Split(site.text, -1) {
		if p = strings.TrimSpace(p); len(p) >= 8 {
			parts = append(parts, p)
		}
	}
	for _, q := range qs {
		all := true
		for _, p := range parts {
			if !strings.Contains(q.SQL, p) {
				all = false
				break
			}
		}
		if all && len(parts) > 0 {
			return true
		}
	}
	return false
}

// TestIndexedBySites pins the inventory of INDEXED BY hints in the source and
// lists the ones no test runs.
func TestIndexedBySites(t *testing.T) {
	sites := indexedBySites(t)
	var b strings.Builder
	for _, s := range sites {
		fmt.Fprintf(&b, "%s %s\n", s.pos, s.index)
	}
	planGolden(t, "sites.golden", b.String())

	qs := loadCaptured(t)
	var u strings.Builder
	for _, s := range sites {
		if !covered(s, qs) {
			fmt.Fprintf(&u, "%s %s\n", s.pos, s.index)
		}
	}
	planGolden(t, "uncovered.golden", u.String())
}
