package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/declared"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const declaredLinksYAML = `links:
  - from: dispatch
    to: updateStatus
    kind: CALLS
    reason: plugin table
  - from: dispatch
    to: Missing
    kind: CALLS
    reason: gone
disputed:
  - from: handleCallback
    to: updateStatus
    reason: dead path
`

// TestDeclaredEdgeAnsweredWithLabel proves the callers answer itself shows a
// declared edge labelled "declared", lists the disputed edge under a note, and
// carries the stale link and the declared/indexed conflict.
func TestDeclaredEdgeAnsweredWithLabel(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".graphlume"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, declared.Path), []byte(declaredLinksYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := declared.Load(root)
	if err != nil {
		t.Fatal(err)
	}

	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	seedPaymentGraph(ctx, reg, run.ID)

	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	file := model.File{Path: "api/Dispatch.java", Language: "java", ContentHash: "h3", ParseStatus: "ok"}
	fileID, _ := w.AddFile(ctx, &file)
	disp := model.Symbol{
		FileID: fileID, Kind: model.KindMethod, Name: "dispatch", FQN: "api.Dispatch#dispatch", Exported: true,
		Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 9}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
	}
	dispID, _ := w.AddSymbol(ctx, &disp)
	_ = w.Flush(ctx)
	_ = w.Close()
	hits, err := reg.FindSymbolsByName(ctx, run.ID, "updateStatus", "", 2)
	if err != nil || len(hits) != 1 {
		t.Fatalf("updateStatus %v %v", hits, err)
	}
	if _, err := reg.AddResolvedEdges(ctx, run.ID, []model.Edge{{
		SrcID: dispID, DstID: hits[0].ID, Kind: model.EdgeReferences, Confidence: model.ConfidenceMedium,
		Evidence: model.Evidence{FilePath: file.Path, Range: model.Range{Start: model.Position{Line: 4}}, Source: model.SourceSourceCode},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.BindDeclaredEdges(ctx, run.ID, declaredInput(f)); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	cfg := config.Defaults()
	cfg.ProjectName = "testproj"
	cfg.RepoRoot = root
	srv, err := New(Deps{Registry: reg, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(context.Background(), serverT) }()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	sess, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	text := resultText(callTool(t, sess, "callers", map[string]any{"name": "updateStatus"}))
	for _, want := range []string{
		"declared: plugin table",                     // the edge is answered and labelled
		"disputed, hidden from answers",              // the hidden edge is listed
		"handleCallback -> updateStatus (dead path)", // ...with its pair and reason
		"stale declared link dispatch -> Missing",    // a link whose end is gone
		"declared edge conflict",                     // declared vs indexed disagree
	} {
		if !strings.Contains(text, want) {
			t.Errorf("callers answer lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "receiver type matches") {
		t.Errorf("the disputed indexed edge is still answered:\n%s", text)
	}
}
