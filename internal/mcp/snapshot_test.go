package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type probeIn struct{}
type probeOut struct {
	Before int64 `json:"before"`
	After  int64 `json:"after"`
}

// TestAnswerReadsOneSnapshot: a writer committing in the middle of a call is
// not visible to that call.
func TestAnswerReadsOneSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "i.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	srv, err := New(Deps{Registry: reg, Config: config.Defaults()})
	if err != nil {
		t.Fatal(err)
	}
	first := run.ID
	addTool(srv, nil, &sdk.Tool{Name: "probe_snapshot", Description: "test", OutputSchema: json.RawMessage(`{"type":"object"}`)},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ probeIn) (*sdk.CallToolResult, probeOut, error) {
			var out probeOut
			cur, err := reg.CurrentRun(ctx)
			if err != nil {
				return nil, out, err
			}
			out.Before = cur.ID
			next, err := reg.BeginRun(context.Background(), "fast", "")
			if err != nil {
				return nil, out, err
			}
			if err := reg.CommitRun(context.Background(), next.ID); err != nil {
				return nil, out, err
			}
			cur, err = reg.CurrentRun(ctx)
			if err != nil {
				return nil, out, err
			}
			out.After = cur.ID
			return nil, out, nil
		})
	ct, st := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, st) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	res, err := sess.CallTool(ctx, &sdk.CallToolParams{Name: "probe_snapshot", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var got probeOut
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	before, after := got.Before, got.After
	if before != first || after != first {
		t.Fatalf("call saw runs %d then %d; both must be %d", before, after, first)
	}
	if now, _ := reg.CurrentRun(ctx); now.ID == first {
		t.Fatalf("writer did not commit a new run")
	}
}
