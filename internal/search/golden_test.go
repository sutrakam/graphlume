package search_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

type goldenSet struct {
	Docs []struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	} `json:"docs"`
	Queries []struct {
		Q    string   `json:"q"`
		Want []string `json:"want"`
	} `json:"queries"`
}

// stemmedExpansion is the expanded column as it was written while the index
// stemmed its words: each identifier's camelCase and snake_case parts only.
func stemmedExpansion(src string) string {
	seen := map[string]bool{}
	var parts []string
	for _, f := range strings.FieldsFunc(src, func(r rune) bool {
		return !(r == '_' || ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9'))
	}) {
		for _, w := range search.SplitIdentifier(f) {
			if !seen[w] {
				seen[w] = true
				parts = append(parts, w)
			}
		}
	}
	return strings.Join(parts, " ")
}

// TestSearchGoldenNoRegression: over testdata/search_golden.json, the index
// this build creates finds at least as many wanted files in its top ten as
// the stemmed index it replaced. The stemmed one is rebuilt here beside it, so
// the comparison is made on the same corpus and the same queries every run.
func TestSearchGoldenNoRegression(t *testing.T) {
	ctx := context.Background()
	raw, err := os.ReadFile("testdata/search_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g goldenSet
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Queries) < 30 {
		t.Fatalf("golden set has %d queries, want at least 30", len(g.Queries))
	}

	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1,'ready',1,0)`)
	exec(`CREATE VIRTUAL TABLE temp.stemmed_fts USING fts5(path, content, expanded, tokenize = 'porter unicode61')`)
	for i, d := range g.Docs {
		id := int64(i + 1)
		exec(`INSERT INTO files(id, index_run_id, path, content_hash, language) VALUES(?,1,?,'h','text')`, id, d.Path)
		exec(`INSERT INTO files_fts(rowid, path, content, expanded) VALUES(?,?,?,?)`,
			id, d.Path, d.Content, search.ExpandIdentifiers(d.Content))
		exec(`INSERT INTO files_fts_map(fts_rowid, file_id) VALUES(?,?)`, id, id)
		exec(`INSERT INTO temp.stemmed_fts(rowid, path, content, expanded) VALUES(?,?,?,?)`,
			id, d.Path, d.Content, stemmedExpansion(d.Content))
	}

	reg := registry.New(db)
	stemmedTop := func(match string) []string {
		rows, err := db.QueryContext(ctx, `
			SELECT f.path FROM temp.stemmed_fts x JOIN files f ON f.id = x.rowid
			 WHERE stemmed_fts MATCH ? ORDER BY bm25(stemmed_fts), f.path LIMIT 10`, match)
		if err != nil {
			t.Fatalf("stemmed %q: %v", match, err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				t.Fatal(err)
			}
			out = append(out, p)
		}
		return out
	}
	recall := func(got, want []string) float64 {
		in := map[string]bool{}
		for _, p := range got {
			in[p] = true
		}
		n := 0
		for _, w := range want {
			if in[w] {
				n++
			}
		}
		return float64(n) / float64(len(want))
	}

	var now, before float64
	for _, q := range g.Queries {
		match, _ := mcp.FTSQuery(q.Q)
		hits, err := reg.SearchFiles(ctx, match, 10)
		if err != nil {
			t.Fatalf("search %q: %v", q.Q, err)
		}
		var got []string
		for _, h := range hits {
			got = append(got, h.Path)
		}
		r, s := recall(got, q.Want), recall(stemmedTop(match), q.Want)
		if r < s {
			t.Logf("%q: recall@10 %.2f, stemmed %.2f", q.Q, r, s)
		}
		now += r
		before += s
	}
	now /= float64(len(g.Queries))
	before /= float64(len(g.Queries))
	t.Logf("recall@10 over %d queries: %.3f (stemmed index: %.3f)", len(g.Queries), now, before)
	if now < before {
		t.Errorf("recall@10 dropped: %.3f, the stemmed index had %.3f", now, before)
	}
}
