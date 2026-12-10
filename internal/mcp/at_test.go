package mcp

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/revision"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestAtRevisionAnswersOldCallersMCP: a front-door call with at answers from
// that revision's index, not the live one, labelled with the commit and with
// the files that index could not parse; an action that reads source is
// refused with at.
func TestAtRevisionAnswersOldCallersMCP(t *testing.T) {
	ctx := context.Background()
	live, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = live.Close() })
	liveReg := registry.New(live)
	run, err := liveReg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := liveReg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	// The old revision's index: the payment graph, and one file it could
	// not parse.
	oldPath := filepath.Join(t.TempDir(), "old.db")
	old, err := store.Open(ctx, store.Options{Path: oldPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, old.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	oldReg := registry.New(old)
	oldRun, err := oldReg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	seedPaymentGraph(ctx, oldReg, oldRun.ID)
	w, err := oldReg.NewWriter(ctx, oldRun.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddFile(ctx, &model.File{Path: "svc/Broken.java", Language: "java", ContentHash: "h3",
		ParseStatus: model.ParseStatusFailed, ParseError: "unspecified: gave up"}); err != nil {
		t.Fatal(err)
	}
	_ = w.Flush(ctx)
	_ = w.Close()
	if err := oldReg.CommitRun(ctx, oldRun.ID); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	const commit = "0123456789abcdef0123456789abcdef01234567"
	var asked string
	cfg := config.Defaults()
	cfg.ProjectName = "testproj"
	cfg.MCPProfile = config.MCPCompact
	srv, err := New(Deps{Registry: liveReg, Config: cfg, OpenRevision: func(ctx context.Context, rev string) (*revision.Index, error) {
		asked = rev
		ix := &revision.Index{Rev: rev, Commit: commit, Path: oldPath, Source: revision.SourceSnapshot}
		db, err := store.Open(ctx, store.Options{Path: oldPath, ReadOnly: true})
		if err != nil {
			return nil, err
		}
		defer func() { _ = db.Close() }()
		r := registry.New(db)
		cur, err := r.CurrentRun(ctx)
		if err != nil {
			return nil, err
		}
		ix.Parse, err = r.ParseSummary(ctx, cur.ID)
		return ix, err
	}})
	if err != nil {
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(context.Background(), serverT) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	now := resultText(callTool(t, sess, "graphlume", map[string]any{"action": "callers", "name": "updateStatus"}))
	if strings.Contains(now, "handleCallback") {
		t.Fatalf("the live index answered with the old caller:\n%s", now)
	}
	res := callTool(t, sess, "graphlume", map[string]any{"action": "callers", "name": "updateStatus", "at": "v1.0"})
	text := resultText(res)
	if res.IsError || !strings.Contains(text, "handleCallback") {
		t.Fatalf("at v1.0 did not answer with the old caller:\n%s", text)
	}
	if asked != "v1.0" || !strings.Contains(text, commit[:12]) {
		t.Errorf("asked %q; the answer is not labelled with %s:\n%s", asked, commit[:12], text)
	}
	if !strings.Contains(text, "svc/Broken.java") {
		t.Errorf("the answer does not name the file that revision's index could not parse:\n%s", text)
	}

	refused := callTool(t, sess, "graphlume", map[string]any{"action": "context", "query": "x", "at": "v1.0"})
	if !refused.IsError || !strings.Contains(resultText(refused), "invalid_argument") {
		t.Errorf("context with at was not refused:\n%s", resultText(refused))
	}
}
