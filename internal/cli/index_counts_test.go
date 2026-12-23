package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// CLI end-to-end CFG-11: index printed References 5453 while the index held
// 5488 rows; the difference was the documentation mentions, which are written
// as references (kind documents) and were not counted.
func TestIndexReferencesCountIsTheRowsTheIndexHolds(t *testing.T) {
	parallelTest(t)
	r := newImpactRepo(t)
	r.write(t, "go.mod", "module example.com/a\n\ngo 1.22\n")
	r.write(t, "a.go", "package a\n\nfunc Save() int { return 1 }\n\nfunc Use() int { return Save() }\n")
	r.write(t, "README.md", "# A\n\nCall `Save` to keep it, and `Use` to read it.\n")
	r.commit(t, "base", "go.mod", "a.go", "README.md")
	out, err := run(t, r.root, "index", "--full", "--json")
	if err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	var rep struct {
		References int64 `json:"references"`
	}
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &rep); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	q, err := run(t, r.root, "query", "--json", "select count(*) as n, sum(kind = 'documents') as d from symbol_references")
	if err != nil {
		t.Fatalf("query: %v\n%s", err, q)
	}
	var rows struct {
		Rows []struct {
			N float64 `json:"n"`
			D float64 `json:"d"`
		} `json:"rows"`
	}
	if err := json.Unmarshal([]byte(q), &rows); err != nil || len(rows.Rows) != 1 {
		t.Fatalf("decode query: %v\n%s", err, q)
	}
	n, d := rows.Rows[0].N, rows.Rows[0].D
	if d == 0 {
		t.Fatalf("fixture: no documentation mention was indexed\n%s", q)
	}
	if float64(rep.References) != n {
		t.Errorf("index printed %d references, the index holds %v (%v of them documents)", rep.References, n, d)
	}
}
