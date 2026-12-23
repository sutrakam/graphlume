package pipeline

import (
	"context"
	"maps"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// TestUpdateDropsTheEdgeOfAReboundSite: a file that did not change can come to
// name another definition because one was added elsewhere. The edge to the old
// one must go: an updated index kept it beside the new one, where a new index
// of the same tree has only the new one. Each case adds files; its edges of
// kind that leave from are then exactly those a new index holds.
func TestUpdateDropsTheEdgeOfAReboundSite(t *testing.T) {
	for name, c := range map[string]struct {
		kind, file string
		tree, add  map[string]string
	}{
		"table declared again in an earlier file": {
			kind: "WRITES", file: "store/q.go",
			tree: map[string]string{
				"m/two.sql":  "CREATE TABLE orders (id INT);\n",
				"store/q.go": "package store\n\nfunc Save(db DB) {\n\tdb.Exec(\"INSERT INTO orders (id) VALUES (?)\", 1)\n}\n",
			},
			add: map[string]string{"a/one.sql": "CREATE TABLE orders (id INT);\n"},
		},
		"configuration key declared again in an earlier file": {
			kind: "CONFIGURED_BY", file: "app/c.go",
			tree: map[string]string{
				"m/.env":   "ORDER_LIMIT=1\n",
				"app/c.go": "package app\n\nimport \"os\"\n\nfunc Limit() string {\n\treturn os.Getenv(\"ORDER_LIMIT\")\n}\n",
			},
			add: map[string]string{"a/.env": "ORDER_LIMIT=2\n"},
		},
		"client call a second route matches": {
			kind: "CONSUMES", file: "web/c.js",
			tree: map[string]string{
				"m/server.js": "const express = require('express');\nconst app = express();\napp.get('/api/orders', (req, res) => { res.send('1'); });\n",
				"web/c.js":    "export async function load() {\n  return fetch('/api/orders');\n}\n",
			},
			add: map[string]string{"a/server.js": "const express = require('express');\nconst app = express();\napp.get('/api/orders', (req, res) => { res.send('2'); });\n"},
		},
		"assignment to a name a second definition shares": {
			kind: "WRITES", file: "p/set.go",
			tree: map[string]string{
				"p/set.go": "package p\n\nfunc Set() {\n\ttotal = 1\n}\n",
				"p/one.go": "package p\n\nvar total int\n",
			},
			add: map[string]string{"p/two.go": "package p\n\nvar total int\n"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			to := maps.Clone(c.tree)
			maps.Copy(to, c.add)
			count := func(h *harness) (n int) {
				t.Helper()
				if err := h.db.QueryRowContext(context.Background(),
					`SELECT COUNT(*) FROM edges_v WHERE index_run_id = ? AND kind = ? AND evidence_file = ?`,
					h.runID, c.kind, c.file).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			updated := oracleFull(t, c.tree, false)
			if count(updated) == 0 {
				t.Fatalf("the fixture has no %s edge from %s to begin with", c.kind, c.file)
			}
			updated.refreshTo(c.tree, to, false, nil)
			compareOracle(t, "rebound", updated, oracleFull(t, to, false), registry.OracleOptions{})
		})
	}
}

// TestUpdateClearsTheExternalMarkOfACallTheRepositoryNowAnswers: a call of a
// promoted library method leaves the repository until the type declares the
// method itself. The compiler then binds it, and it must not still read as a
// library call.
func TestUpdateClearsTheExternalMarkOfACallTheRepositoryNowAnswers(t *testing.T) {
	from := map[string]string{
		"go.mod":   "module example.com/ext\n\ngo 1.22\n",
		"s/s.go":   "package s\n\nimport \"bufio\"\n\ntype W struct{ *bufio.Writer }\n",
		"p/use.go": "package p\n\nimport \"example.com/ext/s\"\n\nfunc Use(w *s.W) error {\n\treturn w.Flush()\n}\n",
	}
	to := maps.Clone(from)
	to["s/flush.go"] = "package s\n\nfunc (w *W) Flush() error { return w.Writer.Flush() }\n"

	updated := oracleFull(t, from, true)
	if externalSiteCount(t, updated, "p/use.go", 6) == 0 {
		t.Skip("no GOROOT can be found without running anything")
	}
	updated.refreshTo(from, to, true, nil)
	compareOracle(t, "external/now-local", updated, oracleFull(t, to, true), registry.OracleOptions{})
}
