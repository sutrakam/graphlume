package infer

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestAWriteReferenceBecomesAWritesEdge: an assignment target bound to a field
// is recorded as WRITES, not REFERENCES, so "who writes this field" has an answer.
func TestAWriteReferenceBecomesAWritesEdge(t *testing.T) {
	file := "pkg/s.go"
	d := def(1000, "field", file, "count", 100)
	idx := map[string][]registry.SymbolIndexEntry{"count": {d}}
	fr := registry.FileRefs{
		FileID: 100, Path: file, Language: "go",
		Symbols: within(90, file, "S.Inc"),
		Refs: []registry.Reference{
			{ID: 1, Name: "count", Kind: "reference.write", Receiver: "s", ReceiverKind: model.ReceiverName, Line: 5},
		},
	}
	edges, _, _ := resolveOne(t, New(idx, Options{}), fr)
	if len(edges) != 1 || edges[0].Kind != model.EdgeWrites || edges[0].DstID != 1000 {
		t.Fatalf("edges = %+v, want one WRITES edge to the field", edges)
	}
}
