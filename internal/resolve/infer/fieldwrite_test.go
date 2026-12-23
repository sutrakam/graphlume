package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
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

// TestAFieldNamedLikeATableIsNotTheTable: `req.user = …` in a middleware
// bound to the table `user` an entity file declares, and `references user`
// on the table listed it as a write. A table is bound by the data-access
// pass from SQL and ORM calls; a name in code that matches it is a field or a
// variable.
func TestAFieldNamedLikeATableIsNotTheTable(t *testing.T) {
	file := "src/user/auth.middleware.ts"
	tbl := def(1000, string(model.KindTable), "src/user/user.entity.ts", "user", 101)
	tbl.FQN = "table:user"
	idx := map[string][]registry.SymbolIndexEntry{"user": {tbl}}
	fr := registry.FileRefs{
		FileID: 100, Path: file, Language: "typescript",
		Symbols: within(90, file, "AuthMiddleware.use"),
		Refs: []registry.Reference{
			{ID: 1, Name: "user", Kind: "reference.write", Receiver: "req", ReceiverKind: model.ReceiverName, Line: 5},
			{ID: 2, Name: "user", Kind: "reference", Line: 6},
		},
	}
	edges, _, _ := resolveOne(t, New(idx, Options{}), fr)
	if len(edges) != 0 {
		t.Fatalf("edges = %+v, want none: a field is not a table", edges)
	}
}
