package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// flask src/flask/blueprints.py:32: `class Blueprint(SansioBlueprint)`, where
// SansioBlueprint is sansio/blueprints.py's Blueprint, calls
// `super().__init__(...)`. The walk goes by name, so the parent's name is the
// class's own and was skipped as already seen; the call went one level too
// far, to Scaffold.__init__, which scip-python withdrew. The parent is
// sansio's Blueprint.__init__.
func TestSuperReachesAParentOfTheClassesOwnName(t *testing.T) {
	own := def(1, "method", "src/flask/blueprints.py", "Blueprint.__init__", 10)
	parent := def(2, "method", "src/flask/sansio/blueprints.py", "Blueprint.__init__", 11)
	grand := def(3, "method", "src/flask/sansio/scaffold.py", "Scaffold.__init__", 12)
	idx := index(own, parent, grand,
		def(4, "class", "src/flask/blueprints.py", "Blueprint", 10),
		def(5, "class", "src/flask/sansio/blueprints.py", "Blueprint", 11),
		def(6, "class", "src/flask/sansio/scaffold.py", "Scaffold", 12))
	// By name: Blueprint's supertypes are both Blueprints' bases.
	anc := &fakeAncestry{edges: map[string][]string{"blueprint": {"Blueprint", "Scaffold"}}}
	fr := registry.FileRefs{
		FileID: 10, Path: "src/flask/blueprints.py", Language: "python",
		Symbols: []registry.EnclosingSymbol{
			{ID: 4, Name: "Blueprint", StartLine: 20, EndLine: 60, FQN: "src/flask/blueprints.py:Blueprint", Kind: "class"},
			{ID: 1, Name: "__init__", StartLine: 25, EndLine: 40, FQN: "src/flask/blueprints.py:Blueprint.__init__", Kind: "method"},
		},
		Refs: []registry.Reference{callRef(1, "__init__", model.ReceiverSuper, "super", 32)},
	}
	edges, outs, _ := runTwoPasses(t, New(idx, Options{Ancestry: anc}), fr)
	var got int64
	for _, o := range outs {
		if o.RefID == 1 {
			got = o.SymbolID
		}
	}
	for _, e := range edges {
		if e.DstID == 3 || e.DstID == 1 {
			t.Errorf("edge %+v: super().__init__ bound to the grandparent or to itself", e)
		}
	}
	if got != 2 {
		t.Fatalf("super().__init__(): bound to %d (outcomes %+v), want sansio Blueprint.__init__ (2)", got, outs)
	}
}
