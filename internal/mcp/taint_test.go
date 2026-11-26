package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// seedTaint: a route bound to Handle, which calls db/store.go's Exec, a
// definition that answers to the qualified sink db.Exec.
func seedTaint(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	api := model.File{Path: "api/routes.go", Language: "go", ContentHash: "t1", ParseStatus: "ok", SizeBytes: 400}
	apiID, _ := w.AddFile(ctx, &api)
	store := model.File{Path: "db/store.go", Language: "go", ContentHash: "t2", ParseStatus: "ok", SizeBytes: 400}
	storeID, _ := w.AddFile(ctx, &store)
	add := func(fileID int64, kind model.EntityKind, name, fqn string, line, end int) int64 {
		s := model.Symbol{FileID: fileID, Kind: kind, Name: name, FQN: fqn,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	route := add(apiID, model.KindEndpoint, "POST /orders", "api/routes.go#POST /orders", 3, 3)
	handle := add(apiID, model.KindFunction, "Handle", "api/routes.go:Handle", 5, 15)
	exec := add(storeID, model.KindFunction, "Exec", "db/store.go:Exec", 1, 9)
	_ = w.Flush(ctx)
	_ = w.Close()
	ev := model.Evidence{FilePath: api.Path, Range: model.Range{Start: model.Position{Line: 7}}, Source: model.SourceSourceCode}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
		{SrcID: route, DstID: handle, Kind: model.EdgeExposes, Confidence: model.ConfidenceHigh, Evidence: ev},
		{SrcID: handle, DstID: exec, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: ev},
	})
}

func taintResponse(t *testing.T, fs fullServer) (Response, string) {
	t.Helper()
	res := callTool(t, fs.sess, "taint", map[string]any{})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("taint failed:\n%s", text)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var r Response
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r, text
}

func TestTaintToolReportsAPathNeverExact(t *testing.T) {
	r, text := taintResponse(t, newFullServer(t, seedTaint))
	if len(r.Items) != 1 {
		t.Fatalf("want 1 finding, got %d:\n%s", len(r.Items), text)
	}
	it := r.Items[0]
	if it.Name != "sql-injection" || it.Confidence != string(model.ConfidenceHigh) || !strings.Contains(it.Why, "Handle") {
		t.Fatalf("finding %+v, want sql-injection from Handle at high", it)
	}
	if !strings.Contains(text, "not proven data flows") {
		t.Fatalf("summary must say a finding is a lead:\n%s", text)
	}
}

// No entry points is unresolved, not a clean bill of health.
func TestTaintToolSaysEmptyIsUnresolved(t *testing.T) {
	r, text := taintResponse(t, newFullServer(t, seedChain))
	if len(r.Items) != 0 || !strings.Contains(text, "unresolved") {
		t.Fatalf("want no findings, said to be unresolved:\n%s", text)
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "No entry points") {
		t.Fatalf("notes must say no entry point was found: %v", r.Notes)
	}
}

func TestTaintToolRefusesOutOfRangeBudgets(t *testing.T) {
	fs := newFullServer(t, seedChain)
	for _, args := range []map[string]any{{"max_call_depth": 99}, {"max_states_per_source": -1}} {
		if res := callTool(t, fs.sess, "taint", args); !res.IsError {
			t.Errorf("taint %v was accepted:\n%s", args, resultText(res))
		}
	}
}
