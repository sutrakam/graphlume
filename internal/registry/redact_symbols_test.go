package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const (
	awsKey  = "AKIAIOSFODNN7EXAMPLE"
	ghToken = "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"
	sigLeak = `def connect(key="` + awsKey + `")`
	docLeak = "GITHUB_TOKEN=" + ghToken
)

// TestSymbolTextIsRedactedOnBothWritePaths: the full build (Writer.AddSymbol)
// and an incremental update (ReplaceFile) both store signatures and docs
// redacted, because a credential that never enters the index cannot leak
// from it.
func TestSymbolTextIsRedactedOnBothWritePaths(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}

	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.py", Language: "python", ContentHash: "h1", ParseStatus: "ok"}
	fid, err := w.AddFile(ctx, &f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "connect", FQN: "a.connect",
		Signature: sigLeak, Doc: docLeak, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()

	f2 := model.File{Path: "b.py", Language: "python", ContentHash: "h2", ParseStatus: "ok"}
	syms := []model.Symbol{{Kind: model.KindFunction, Name: "connect2", FQN: "b.connect2",
		Signature: sigLeak, Doc: docLeak, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	if err := r.ReplaceFile(ctx, run.ID, &f2, syms, nil, AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}

	rows, err := db.QueryContext(ctx,
		`SELECT fqn, COALESCE(signature,''), COALESCE(doc,'') FROM symbols WHERE index_run_id = ? ORDER BY fqn`, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	n := 0
	for rows.Next() {
		var fqn, sig, doc string
		if err := rows.Scan(&fqn, &sig, &doc); err != nil {
			t.Fatal(err)
		}
		n++
		for _, s := range []string{sig, doc} {
			if strings.Contains(s, awsKey) || strings.Contains(s, ghToken) {
				t.Errorf("%s stored a credential: %q", fqn, s)
			}
			if !strings.Contains(s, "[REDACTED:") {
				t.Errorf("%s: %q has no placeholder; a redaction must be visible", fqn, s)
			}
		}
	}
	if n != 2 {
		t.Fatalf("%d symbols stored, want 2", n)
	}
}
