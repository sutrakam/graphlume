package registry

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// protoCallFixture declares one rpc in several .proto files (path -> content
// hash) and one gRPC client call of it.
func protoCallFixture(t *testing.T, r *Registry, protos map[string]string, svcBody ...int64) (int64, map[int64]bool) {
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
		if len(svcBody) > 0 {
			svc := model.Symbol{Kind: model.KindInterface, Name: "ProductCatalogService", FQN: path + ":ProductCatalogService",
				FileID: fileID, Range: model.Range{Start: model.Position{Line: 11}, End: model.Position{Line: 14}},
				BodyHash: svcBody[0], Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			if _, err := w.AddSymbol(ctx, &svc); err != nil {
				t.Fatal(err)
			}
			svcBody = svcBody[1:]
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

// Copies that differ outside the service (one adds a go_package option) but
// declare the service identically bind too, one tier lower: the package could
// differ.
func TestGRPCCallBindsToCopiesWithIdenticalService(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	runID, _ := protoCallFixture(t, r, map[string]string{
		"src/cartservice/protos/demo.proto": "one",
		"src/checkoutservice/demo.proto":    "two",
	}, 42, 42)
	st, err := r.BindClientCalls(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Bound != 1 || st.Ambiguous != 0 {
		t.Fatalf("stats = %+v, want the call bound", st)
	}
	edges := consumesEdges(t, r, runID)
	if len(edges) != 2 {
		t.Fatalf("got %d CONSUMES edges, want 2", len(edges))
	}
	for _, e := range edges {
		if e.Confidence != model.ConfidenceMedium {
			t.Errorf("edge confidence = %s, want medium", e.Confidence)
		}
	}
}
