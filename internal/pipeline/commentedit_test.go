package pipeline

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// commentTree is a module whose main file has a row in most tables that hold a
// line: calls in and out of the file and the module, an implementation, a
// field, SQL, a setting, a request to a service, a raw string over several lines.
var commentTree = map[string]string{
	"go.mod":           "module example.com/c\n\ngo 1.22\n",
	"store/iface.go":   "package store\n\ntype Runner interface{ Run(n int) error }\n",
	"store/schema.sql": "CREATE TABLE orders (id INTEGER PRIMARY KEY);\n",
	"use/use.go": "package use\n\nimport \"example.com/c/store\"\n\nfunc Use(s *store.Store) error {\n" +
		"\ts.Count++\n\treturn s.Run(store.Limit)\n}\n",
	"store/store.go": commentFile,
}

const commentFile = `package store

import (
	"database/sql"
	"net/http"
	"os"
	"strings"
)

// Limit is how many.
const Limit = 3

// Store holds orders.
type Store struct {
	db    *sql.DB
	Count int // rows seen
}

// Run reads orders.
func (s *Store) Run(n int) error {
	home := os.Getenv("ORDER_HOME")
	if strings.TrimSpace(home) == "" { // nothing set
		n = helper(n)
	}
	_, err := s.db.Exec(` + "`" + `
		INSERT INTO orders (id)
		VALUES (1)` + "`" + `)
	s.Count = n
	_, _ = http.Get("http://billing/v1/orders")
	return err
}

const schema = ` + "`" + `
CREATE TABLE refunds (
	id INTEGER PRIMARY KEY,
	total INTEGER NOT NULL
);` + "`" + `

func init() { _ = helper(1) }

func init() { _ = helper(2) }

func helper(n int) int { return n + Limit }
`

// lineRows is every row the oracle leaves out and a comment moves.
func (h *harness) lineRows() []string {
	h.t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT 'external ' || f.path || ' ' || x.line || ' ' || x.col FROM external_sites x JOIN files f ON f.id = x.file_id`,
		`SELECT 'hash ' || f.path || ' ' || s.fqn || ' ' || s.start_line || ' ' || COALESCE(s.sig_hash,'') || ' ' || COALESCE(s.body_hash,'') || ' ' || COALESCE(s.stable_key,'')
		   FROM symbols s JOIN files f ON f.id = s.file_id`,
		`SELECT 'text ' || f.path || ' ' || s.fqn || ' ' || s.start_line FROM defs_fts d JOIN symbols s ON s.id = d.rowid JOIN files f ON f.id = s.file_id
		  WHERE defs_fts MATCH 'expanded : "zebra"'`,
	} {
		rows, err := h.db.QueryContext(context.Background(), q)
		if err != nil {
			h.t.Fatal(err)
		}
		for rows.Next() {
			var s sql.NullString
			if err := rows.Scan(&s); err != nil {
				h.t.Fatal(err)
			}
			out = append(out, s.String)
		}
		if err := rows.Err(); err != nil {
			h.t.Fatal(err)
		}
		_ = rows.Close()
	}
	slices.Sort(out)
	return out
}

func treeWith(tree map[string]string, p, body string) map[string]string {
	out := maps.Clone(tree)
	out[p] = body
	return out
}

// sameAsFull applies the step and compares every row with a full index of the
// result, the derived ones included. Two sections are left out: run_stats,
// whose count of unreferenced definitions an incremental pass leaves to the
// scan that reads it, and, where a file was replaced and its rows have new ids,
// dep_file_out, which packs them.
func sameAsFull(t *testing.T, from, to map[string]string, withTypes bool) IncrementalStats {
	t.Helper()
	inc := oracleFull(t, from, withTypes)
	stats := inc.refreshTo(from, to, withTypes, nil)
	full := oracleFull(t, to, withTypes)
	for _, s := range inc.oracle(registry.OracleOptions{}).Diff(full.oracle(registry.OracleOptions{})) {
		if s == "run_stats" || s == "dep_file_out" && stats.CommentOnly < stats.Modified {
			continue
		}
		got, want := inc.oracleRows(s, registry.OracleOptions{}), full.oracleRows(s, registry.OracleOptions{})
		t.Errorf("%s differs from a full index\n got  %s\n want %s", s, strings.Join(got, "\n      "), strings.Join(want, "\n      "))
	}
	if got, want := inc.lineRows(), full.lineRows(); !slices.Equal(got, want) {
		t.Errorf("rows outside the oracle differ\n got  %s\n want %s", strings.Join(got, "\n      "), strings.Join(want, "\n      "))
	}
	return stats
}

// TestCommentOnlyGoEditKeepsTheRows: an edit that changes only comments leaves
// what a full index of the new text holds, and resolves and checks nothing.
func TestCommentOnlyGoEditKeepsTheRows(t *testing.T) {
	const p = "store/store.go"
	replace := func(old, cur string) string {
		if !strings.Contains(commentFile, old) {
			t.Fatalf("the fixture has no %q", old)
		}
		return strings.Replace(commentFile, old, cur, 1)
	}
	// The rest differ from these in where the lines go and not in what the
	// compiler proves.
	typed := map[string]bool{"lines in a body": true, "above everything": true, "down by one": true}
	for name, body := range map[string]string{
		"at the end":            commentFile + "\n// The end.\n",
		"on a line of code":     replace("s.Count = n\n", "s.Count = n // kept\n"),
		"above everything":      "// Copyright someone.\n\n" + commentFile,
		"lines in a body":       replace("\ts.Count = n\n", "\t// zebra\n\t// crossing\n\ts.Count = n\n"),
		"new documentation":     replace("// Run reads orders.\n", "// Run reads orders\n// and writes one.\n"),
		"documentation removed": replace("// Store holds orders.\n", ""),
		"reworded":              replace("// nothing set", "// no home"),
		"a block over lines":    replace("func helper", "/* zebra\n   crossing\n*/\nfunc helper"),
		"blank lines":           replace("\n\nfunc helper", "\n\n\n\nfunc helper"),
		"up here, down there":   strings.Replace(replace("// Limit is how many.\n", ""), "\nfunc init() { _ = helper(2) }", "\n// two\n// more\nfunc init() { _ = helper(2) }", 1),
		// Each line lands where the line after it was.
		"down by one": replace("func (s *Store) Run", "//\nfunc (s *Store) Run"),
	} {
		t.Run(name, func(t *testing.T) {
			stats := sameAsFull(t, commentTree, treeWith(commentTree, p, body), typed[name])
			if stats.CommentOnly != 1 || stats.Modified != 1 || stats.ReResolved != 0 {
				t.Errorf("comment-only %d, modified %d, resolved again %d; want 1, 1, 0", stats.CommentOnly, stats.Modified, stats.ReResolved)
			}
		})
	}
}

// TestGoEditThatIsMoreThanComments: a comment something acts on, and an edit
// that moves a token, are replaced as any other edit is.
func TestGoEditThatIsMoreThanComments(t *testing.T) {
	small := "package store\n\nimport \"fmt\"\n\n// Say speaks.\nfunc Say() { fmt.Println(1); fmt.Println(2) }\n"
	for name, tc := range map[string]struct{ from, to string }{
		"a literal":                {small, strings.Replace(small, "(2)", "(3)", 1)},
		"a column":                 {small, strings.Replace(small, "1);", "1); /* then */", 1)},
		"a line split":             {small, strings.Replace(small, "1); fmt", "1); /*\n*/ fmt", 1)},
		"a build constraint":       {small, "//go:build ignore\n\n" + small},
		"a constraint gone":        {"//go:build ignore\n\n" + small, small},
		"a constraint reworded":    {"//go:build ignore\n\n" + small, "//go:build !ignore\n\n" + small},
		"above a constraint":       {"//go:build !ignore\n\n" + small, "// Copyright.\n\n//go:build !ignore\n\n" + small},
		"an old constraint":        {"// +build ignore\n\n" + small, "// +build ignore\n// text\n" + small},
		"a directive":              {small, strings.Replace(small, "func Say", "//go:noinline\nfunc Say", 1)},
		"a line directive":         {small, strings.Replace(small, "func Say", "//line other.go:7\nfunc Say", 1)},
		"generated from now on":    {small, "// Code generated by tool. DO NOT EDIT.\n\n" + small},
		"a cgo preamble":           {"package store\n\n// int a;\nimport \"C\"\n\nfunc Say() {}\n", "package store\n\n// int a; int b;\nimport \"C\"\n\nfunc Say() {}\n"},
		"a router":                 {"package store\n\nimport \"github.com/go-chi/chi/v5\"\n\nfunc Routes(r chi.Router) { r.Get(\"/a\", nil) }\n", "package store\n\nimport \"github.com/go-chi/chi/v5\"\n\n// Routes adds.\nfunc Routes(r chi.Router) { r.Get(\"/a\", nil) }\n"},
		"a topic in another place": {"package store\n\nimport \"example.com/c/use\"\n\nvar W = Writer{Topic: use.Name}\n", "package store\n\nimport \"example.com/c/use\"\n\n// a writer\nvar W = Writer{Topic: use.Name}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			from := treeWith(commentTree, "store/say.go", tc.from)
			if stats := sameAsFull(t, from, treeWith(from, "store/say.go", tc.to), false); stats.CommentOnly != 0 {
				t.Errorf("taken for a change of comments")
			}
		})
	}
}

// TestCommentEditBesideAnother: the edit that is more than comments is resolved
// in the same pass, against the rows the other one moved.
func TestCommentEditBesideAnother(t *testing.T) {
	to := treeWith(commentTree, "store/store.go", "// Top.\n\n"+commentFile)
	to["use/use.go"] = strings.Replace(commentTree["use/use.go"], "store.Limit)", "store.Limit + 1)", 1)
	stats := sameAsFull(t, commentTree, to, true)
	if stats.CommentOnly != 1 || stats.Modified != 2 {
		t.Errorf("comment-only %d of %d modified, want 1 of 2", stats.CommentOnly, stats.Modified)
	}
}

// TestCommentEditNeedsTheIndexedText: rows an earlier extractor wrote, or that
// another text than the stored one gave, are not moved.
func TestCommentEditNeedsTheIndexedText(t *testing.T) {
	for name, stale := range map[string]string{
		"an earlier extractor": `UPDATE files SET extractor_version = '1' WHERE path = 'store/store.go'`,
		"another hash":         `UPDATE files SET content_hash = 'x' WHERE path = 'store/store.go'`,
		"a row on no line":     `UPDATE symbol_references SET start_line = 9 WHERE id = (SELECT min(r.id) FROM symbol_references r JOIN files f ON f.id = r.file_id WHERE f.path = 'store/store.go')`,
	} {
		t.Run(name, func(t *testing.T) {
			h := oracleFull(t, commentTree, true)
			if _, err := h.db.ExecContext(context.Background(), stale); err != nil {
				t.Fatal(err)
			}
			to := treeWith(commentTree, "store/store.go", "// Top.\n\n"+commentFile)
			if stats := h.refreshTo(commentTree, to, true, nil); stats.CommentOnly != 0 || stats.Modified != 1 {
				t.Errorf("comment-only %d of %d modified, want 0 of 1", stats.CommentOnly, stats.Modified)
			}
		})
	}
}
