package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestDocRedacted: a credential written in a doc comment is captured by the
// parser and stored redacted, so the index never holds it.
func TestDocRedacted(t *testing.T) {
	ctx := context.Background()
	src := "package a\n\n// Connect dials the host with " + docLeak + " set.\nfunc Connect() {}\n"
	p := parse.NewRegistry().ForFile("a.go")
	res, err := p.Parse(ctx, "a.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) == 0 || !strings.Contains(res.Symbols[0].Doc, ghToken) {
		t.Fatalf("parser did not capture the doc: %+v", res.Symbols)
	}
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"}
	for i := range res.Symbols {
		if res.Symbols[i].FQN == "" {
			res.Symbols[i].FQN = model.DefaultFQN("a.go", res.Symbols[i].Name)
		}
	}
	if err := r.ReplaceFile(ctx, run.ID, &f, res.Symbols, nil, AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	var doc string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(doc,'') FROM symbols WHERE name = 'Connect'`).Scan(&doc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(doc, ghToken) || !strings.Contains(doc, "[REDACTED:") {
		t.Errorf("stored doc = %q, want the token redacted", doc)
	}
}
