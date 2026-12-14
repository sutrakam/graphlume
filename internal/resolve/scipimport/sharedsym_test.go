package scipimport

import (
	"context"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/pkg/model"
)

// A compiler symbol string that is not unique across the repository:
// scip-dotnet drops the namespace, so two projects that each declare a
// `Renderer` class share one symbol string. A reference inside project A must
// bind to A's class and one inside project B to B's, never to whichever
// definition the importer read last.
const symSharedRenderer = "scip-dotnet nuget . . Output/Renderer#"

func sharedDefDoc(path string) *scippb.Document {
	return &scippb.Document{
		RelativePath:     path,
		Language:         "go",
		PositionEncoding: scippb.PositionEncoding_UTF8CodeUnitOffsetFromLineStart,
		Symbols: []*scippb.SymbolInformation{
			{Symbol: symSharedRenderer, Kind: scippb.SymbolInformation_Class, DisplayName: "Renderer"},
		},
		Occurrences: []*scippb.Occurrence{
			def(symSharedRenderer, rng(2, 6, 2, 14), rng(2, 0, 5, 1)),
		},
	}
}

func sharedUseDoc(path, fn string) *scippb.Document {
	sym := "scip-dotnet nuget . . Output/" + fn + "()."
	return &scippb.Document{
		RelativePath:     path,
		Language:         "go",
		PositionEncoding: scippb.PositionEncoding_UTF8CodeUnitOffsetFromLineStart,
		Symbols: []*scippb.SymbolInformation{
			{Symbol: sym, Kind: scippb.SymbolInformation_Function, DisplayName: fn},
		},
		Occurrences: []*scippb.Occurrence{
			def(sym, rng(3, 5, 3, 10), rng(3, 0, 8, 1)),
			ref(symSharedRenderer, rng(6, 8, 6, 16)),
		},
	}
}

func TestSharedSymbolStringBindsToTheNearestDefinition(t *testing.T) {
	line := func(n int) int { return n }
	reg, runID, ids := indexRun(t,
		indexedSym{"src/A/Renderer.go", "Renderer", "A:Renderer", model.KindClass, line(3)},
		indexedSym{"src/B/Renderer.go", "Renderer", "B:Renderer", model.KindClass, line(3)},
		indexedSym{"src/A/Use.go", "UseA", "A:UseA", model.KindFunction, line(4)},
		indexedSym{"src/B/Use.go", "UseB", "B:UseB", model.KindFunction, line(4)},
	)
	path := scipFile(t,
		sharedDefDoc("src/A/Renderer.go"), sharedDefDoc("src/B/Renderer.go"),
		sharedUseDoc("src/A/Use.go", "UseA"), sharedUseDoc("src/B/Use.go", "UseB"))
	if _, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).
		Import(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	has := func(src, dst string) bool {
		for _, c := range edgeConfidences(t, reg, runID, ids[src], ids[dst]) {
			if c == model.ConfidenceExact {
				return true
			}
		}
		return false
	}
	if !has("A:UseA", "A:Renderer") {
		t.Error("UseA has no exact edge to its own project's Renderer")
	}
	if !has("B:UseB", "B:Renderer") {
		t.Error("UseB has no exact edge to its own project's Renderer")
	}
	if has("A:UseA", "B:Renderer") || has("B:UseB", "A:Renderer") {
		t.Error("a reference bound to the same-named class of the other project")
	}
}
