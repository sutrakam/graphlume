package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

func TestDispatchTargets(t *testing.T) {
	site := func(topic, path string, id int64) dispatchSite {
		return dispatchSite{symID: id, topic: topic, path: path}
	}
	fav := site("shop.features.favorites.add.command", "Features/Favorites/Add.cs", 1)
	fol := site("shop.features.followers.add.command", "Features/Followers/Add.cs", 2)
	ids := func(ss []dispatchSite) []int64 {
		var out []int64
		for _, s := range ss {
			out = append(out, s.symID)
		}
		return out
	}

	// The nearest of two types sharing a tail.
	got, _, amb := dispatchTargets(site("add.command", "Features/Favorites/C.cs", 9), []dispatchSite{fav, fol}, false)
	if amb || len(got) != 1 || got[0].symID != 1 {
		t.Errorf("nearest type: got %v ambiguous=%v", ids(got), amb)
	}
	// Neither is nearer: refused.
	got, _, amb = dispatchTargets(site("add.command", "Other/C.cs", 9), []dispatchSite{fav, fol}, false)
	if !amb || len(got) != 0 {
		t.Errorf("tie: got %v ambiguous=%v, want a refusal", ids(got), amb)
	}
	// A fuller spelling chooses without help from the tree.
	got, _, amb = dispatchTargets(site("followers.add.command", "Other/C.cs", 9), []dispatchSite{fav, fol}, false)
	if amb || len(got) != 1 || got[0].symID != 2 {
		t.Errorf("fuller spelling: got %v ambiguous=%v", ids(got), amb)
	}
	// A name that is not a whole tail of the other is no match:
	// `x.command` is not `add.command`.
	got, _, amb = dispatchTargets(site("x.command", "Features/Favorites/C.cs", 9), []dispatchSite{fav, fol}, false)
	if amb || len(got) != 0 {
		t.Errorf("different type: got %v ambiguous=%v", ids(got), amb)
	}
	// Several consumers of one type: all of them for an event, the nearest
	// or none for a request.
	a := site("app.events.shipped", "app/Listeners/A.php", 3)
	b := site("app.events.shipped", "app/Listeners/B.php", 4)
	got, _, amb = dispatchTargets(site("app.events.shipped", "app/Http/C.php", 9), []dispatchSite{a, b}, true)
	if amb || len(got) != 2 {
		t.Errorf("fan-out: got %v ambiguous=%v", ids(got), amb)
	}
	got, _, amb = dispatchTargets(site("app.events.shipped", "app/Http/C.php", 9), []dispatchSite{a, b}, false)
	if !amb || len(got) != 0 {
		t.Errorf("two handlers of a request: got %v ambiguous=%v, want a refusal", ids(got), amb)
	}
}

// TestBindDispatchWritesAndTakesBackEdges runs the pass on a hand-built run:
// one dispatch site, the handler of the type it names, and an event on a
// broker the pass was not told about, which it leaves alone.
func TestBindDispatchWritesAndTakesBackEdges(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	src := model.SourceSourceCode
	ids := writeContent(t, r, run.ID, []fileSpec{
		{path: "Features/Favorites/Controller.cs", lang: "c_sharp", hash: "h1", syms: []symSpec{
			{fqn: "Features/Favorites/Controller.cs:Add", name: "Add", line: 5, kind: model.KindMethod},
			{fqn: "event:mediatr:add.command", name: "Add.Command", line: 6, kind: model.KindEvent},
			{fqn: "event:kafka:orders", name: "orders", line: 7, kind: model.KindEvent},
		}},
		{path: "Features/Favorites/Add.cs", lang: "c_sharp", hash: "h2", syms: []symSpec{
			{fqn: "Features/Favorites/Add.cs:Handle", name: "Handle", line: 12, kind: model.KindMethod},
			{fqn: "event:mediatr:shop.features.favorites.add.command", name: "Shop.Features.Favorites.Add.Command", line: 12, kind: model.KindEvent},
			{fqn: "event:kafka:orders", name: "orders", line: 13, kind: model.KindEvent},
		}},
	}, []edgeSpec{
		{srcFQN: "Features/Favorites/Controller.cs:Add", dstFQN: "event:mediatr:add.command", kind: model.EdgePublishes, conf: model.ConfidenceMedium, source: src, evFile: "Features/Favorites/Controller.cs", evLine: 6},
		{srcFQN: "Features/Favorites/Add.cs:Handle", dstFQN: "event:mediatr:shop.features.favorites.add.command", kind: model.EdgeConsumes, conf: model.ConfidenceMedium, source: src, evFile: "Features/Favorites/Add.cs", evLine: 12},
	})
	brokers := []DispatchBroker{{Name: "mediatr", Label: "MediatR request"}}
	st, err := r.BindDispatch(ctx, run.ID, brokers)
	if err != nil {
		t.Fatal(err)
	}
	if st.Sites != 1 || st.Bound != 1 || st.Edges != 1 {
		t.Fatalf("first pass: %+v, want 1 site bound by 1 edge", st)
	}
	edges, err := r.Edges(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range edges {
		if e.Kind != model.EdgeCalls {
			continue
		}
		found = true
		if e.SrcID != ids["Features/Favorites/Controller.cs:Add"] || e.DstID != ids["Features/Favorites/Add.cs:Handle"] {
			t.Errorf("edge runs %d -> %d, want the dispatcher -> the handler", e.SrcID, e.DstID)
		}
		if e.Confidence != model.ConfidenceMedium || e.Evidence.Range.Start.Line != 6 ||
			!strings.Contains(e.Evidence.Detail, "MediatR request Add.Command") {
			t.Errorf("edge is %s at line %d, %q", e.Confidence, e.Evidence.Range.Start.Line, e.Evidence.Detail)
		}
	}
	if !found {
		t.Fatal("no CALLS edge written")
	}
	if st, err = r.BindDispatch(ctx, run.ID, brokers); err != nil || st.Edges != 0 || st.Removed != 0 {
		t.Fatalf("second pass: %+v, %v; want no change", st, err)
	}
}
