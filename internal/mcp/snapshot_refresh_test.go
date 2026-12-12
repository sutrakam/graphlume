package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// markingRefresher stands in for the edit check: it re-indexes in place,
// which moves the run's mutation sequence.
type markingRefresher struct {
	reg *registry.Registry
	run int64
}

func (m markingRefresher) Refresh(ctx context.Context) RefreshOutcome {
	m.reg.MarkMutated(ctx, m.run)
	return RefreshOutcome{LastCheck: time.Now(), Refreshed: []string{"a.go"}}
}

type seqOut struct {
	Seq int64 `json:"seq"`
}

// TestRefreshLandsBeforeSnapshot: on a store that holds one read snapshot per
// call, the snapshot is taken after the edit check, so the call reads what the
// check wrote, and the CSR graph's next generation is built by the check.
func TestRefreshLandsBeforeSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "i.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if !db.CanSnapshot() {
		t.Skip("store cannot hold a snapshot here")
	}
	if _, err := store.Migrate(ctx, db.DB, time.Now().Unix); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.go", Language: "go", ParseStatus: "ok"}
	if _, err := w.AddFile(ctx, &f); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	g := graph.New(db, graph.WithCSR())
	if err := g.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	_, seq0, _ := g.CSRGeneration()

	srv, err := New(Deps{Registry: reg, Graph: g, Refresher: markingRefresher{reg: reg, run: run.ID}, Config: config.Defaults()})
	if err != nil {
		t.Fatal(err)
	}
	addTool(srv, nil, &sdk.Tool{Name: "probe_seq", Description: "test", OutputSchema: json.RawMessage(`{"type":"object"}`)},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ probeIn) (*sdk.CallToolResult, seqOut, error) {
			var out seqOut
			err := db.QueryRowContext(ctx, `SELECT mutation_seq FROM index_runs WHERE id = ?`, run.ID).Scan(&out.Seq)
			return nil, out, err
		})
	ct, st := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, st) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: "probe_seq", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var got seqOut
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Seq != seq0+1 {
		t.Fatalf("call read mutation_seq %d, want %d (what the edit check wrote)", got.Seq, seq0+1)
	}
	if _, seq, _ := g.CSRGeneration(); seq != seq0+1 {
		t.Fatalf("CSR generation at seq %d after the edit check, want %d", seq, seq0+1)
	}
}
