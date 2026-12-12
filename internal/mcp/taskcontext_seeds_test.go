package mcp

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// newSeedServer is a server over seedChain plus two definitions named Process
// in different files, so a bare "Process" is ambiguous.
func newSeedServer(t *testing.T) *Server {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", builtSHA)
	if err != nil {
		t.Fatal(err)
	}
	seedChain(ctx, reg, run.ID)
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct{ path, pkg string }{{"billing/run.go", "billing"}, {"ledger/run.go", "ledger"}} {
		f := model.File{Path: p.path, Language: "go", ContentHash: "h" + p.pkg, ParseStatus: "ok", SizeBytes: 100}
		fid, _ := w.AddFile(ctx, &f)
		s := model.Symbol{
			FileID: fid, Kind: model.KindFunction, Name: "Process", FQN: p.pkg + ".Process", Exported: true,
			Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 9}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		_, _ = w.AddSymbol(ctx, &s)
	}
	_ = w.Flush(ctx)
	_ = w.Close()
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.MCPProfile = config.MCPFull
	srv, err := New(Deps{Registry: reg, Graph: graph.New(db), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func hasItem(resp *Response, name string) bool {
	for _, it := range resp.Items {
		if it.Name == name {
			return true
		}
	}
	return false
}

// TestContextExplicitSeeds: a task whose words name nothing still yields the
// pack around the seeds the caller gave, by qualified name or by symbol id.
func TestContextExplicitSeeds(t *testing.T) {
	ctx := context.Background()
	srv := newSeedServer(t)
	const task = "tidy up the quarterly report"

	_, base, err := srv.getTaskContext(ctx, nil, taskContextArgs{Task: task, precisionMinConfidenceArg: precisionMinConfidenceArg{MinConfidence: "low"}})
	if err != nil || base == nil {
		t.Fatalf("unseeded: %v", err)
	}
	if hasItem(base, "leaf") {
		t.Fatalf("the task alone already reaches leaf; the test proves nothing: %+v", base.Items)
	}

	_, resp, err := srv.getTaskContext(ctx, nil, taskContextArgs{Task: task, Seeds: []string{"svc.leaf"},
		// Every tier: the walk to the seed's caller is what is under test.
		precisionMinConfidenceArg: precisionMinConfidenceArg{MinConfidence: "low"}})
	if err != nil || resp == nil {
		t.Fatalf("seeded: %v", err)
	}
	if !hasItem(resp, "leaf") {
		t.Fatalf("seed svc.leaf not in the pack: %+v", resp.Items)
	}
	if !hasItem(resp, "middle") {
		t.Fatalf("the seed's caller was not walked to: %+v", resp.Items)
	}

	// By id.
	id, _, err := srv.currentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cands, _, err := srv.deps.Registry.SymbolCandidates(ctx, id, "leaf", 5)
	if err != nil || len(cands) != 1 {
		t.Fatalf("leaf candidates: %v %v", cands, err)
	}
	_, byID, err := srv.getTaskContext(ctx, nil, taskContextArgs{Task: task, Seeds: []string{strconv.FormatInt(cands[0].ID, 10)}})
	if err != nil || byID == nil || !hasItem(byID, "leaf") {
		t.Fatalf("seed by id: %v %+v", err, byID)
	}
}

// TestAmbiguousSeedRefused: a seed that names two definitions is refused with
// its candidates, and no pack is built from a guess.
func TestAmbiguousSeedRefused(t *testing.T) {
	ctx := context.Background()
	srv := newSeedServer(t)
	res, resp, err := srv.getTaskContext(ctx, nil, taskContextArgs{Task: "tidy up the quarterly report", Seeds: []string{"Process"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp == nil || resp.Outcome != outcomeAmbiguous {
		t.Fatalf("want a disambiguation answer, got %+v", resp)
	}
	text := resp.Summary + " " + strings.Join(resp.Notes, " ")
	for _, it := range resp.Items {
		text += " " + it.FQN + " " + it.Path
	}
	for _, want := range []string{"billing", "ledger"} {
		if !strings.Contains(text, want) {
			t.Errorf("candidate %q missing from the refusal: %s (result %+v)", want, text, res)
		}
	}
	if hasItem(resp, "leaf") || hasItem(resp, "middle") {
		t.Errorf("a pack was built despite the ambiguous seed: %+v", resp.Items)
	}
}
