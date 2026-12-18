package registry

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// protoCallFixture declares one rpc in several .proto files (path -> content
// hash) and one gRPC client call of it.
func protoCallFixture(t *testing.T, r *Registry, protos map[string]string) (int64, map[int64]bool) {
	t.Helper()
	ctx := context.Background()
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[int64]bool{}
	for _, path := range []string{"src/cartservice/protos/demo.proto", "src/checkoutservice/demo.proto", "src/productcatalogservice/demo.proto"} {
		hash, ok := protos[path]
		if !ok {
			continue
		}
		fileID, err := w.AddFile(ctx, &model.File{Path: path, Language: "proto", ContentHash: hash})
		if err != nil {
			t.Fatal(err)
		}
		sig := "RPC /ProductCatalogService/GetProduct"
		sym := model.Symbol{Kind: model.KindEndpoint, Name: sig, FQN: path + "#" + sig, FileID: fileID,
			Range: model.Range{Start: model.Position{Line: 12}}, Exported: true,
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, err := w.AddSymbol(ctx, &sym)
		if err != nil {
			t.Fatal(err)
		}
		ids[id] = true
	}
	clientFile, err := w.AddFile(ctx, &model.File{Path: "src/checkoutservice/main.go", Language: "go", ContentHash: "main"})
	if err != nil {
		t.Fatal(err)
	}
	caller := model.Symbol{Kind: model.KindFunction, Name: "quote", FQN: "src/checkoutservice/main.go:quote",
		FileID: clientFile, Range: model.Range{Start: model.Position{Line: 340}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	callerID, err := w.AddSymbol(ctx, &caller)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AddClientCall(ctx, clientFile, ClientCall{Method: "RPC", Path: "/ProductCatalogService/GetProduct",
		Line: 351, SrcID: callerID, Confidence: model.ConfidenceHigh, Client: "grpc"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return run.ID, ids
}

// The same demo.proto copied into every service's directory declared the rpc
// once per copy, the identical candidates made the call ambiguous, and every
// gRPC call of the repository stayed unbound. Byte-identical copies are one
// contract: the call binds to each.
func TestGRPCCallBindsToIdenticalProtoCopies(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	runID, ids := protoCallFixture(t, r, map[string]string{
		"src/cartservice/protos/demo.proto":    "same",
		"src/checkoutservice/demo.proto":       "same",
		"src/productcatalogservice/demo.proto": "same",
	})
	st, err := r.BindClientCalls(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Bound != 1 || st.Ambiguous != 0 {
		t.Fatalf("stats = %+v, want the call bound", st)
	}
	edges := consumesEdges(t, r, runID)
	if len(edges) != 3 {
		t.Fatalf("got %d CONSUMES edges, want one per copy (3)", len(edges))
	}
	for _, e := range edges {
		if !ids[e.DstID] || e.Confidence != model.ConfidenceHigh {
			t.Errorf("edge %+v: want a high edge to a proto copy", e)
		}
	}
}

// Two proto files that differ may declare the service in different packages:
// still ambiguous, nothing bound.
func TestGRPCCallStaysAmbiguousAcrossDifferentProtos(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	runID, _ := protoCallFixture(t, r, map[string]string{
		"src/cartservice/protos/demo.proto": "one",
		"src/checkoutservice/demo.proto":    "two",
	})
	st, err := r.BindClientCalls(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Bound != 0 || st.Ambiguous != 1 {
		t.Fatalf("stats = %+v, want 1 ambiguous and nothing bound", st)
	}
	if n := len(consumesEdges(t, r, runID)); n != 0 {
		t.Fatalf("got %d CONSUMES edges, want 0", n)
	}
}
