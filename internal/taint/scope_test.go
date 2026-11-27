package taint

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func walkScoped(t *testing.T, in *index, opts Options, changed ...string) Report {
	t.Helper()
	rep, err := Walk(context.Background(), in, DefaultRules(), opts, Scope{Changed: changed})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// withIsland adds n definitions in island/*.go that call each other and that
// no entry point reaches.
func withIsland(in index, n int) index {
	in.FilePath[50] = "island/a.go"
	for i := 0; i < n; i++ {
		id := int64(5000 + i)
		in.Symbols = append(in.Symbols, fn(id, 50, fmt.Sprintf("I%d", i), fmt.Sprintf("island/a.go:I%d", i), 100+i, 100+i))
		if i > 0 {
			in.Edges = append(in.Edges, call(id-1, id, model.ConfidenceHigh))
		}
	}
	return in
}

// A walk reads what its entry points reach, never the rest of the index:
// a component no entry point reaches is never read, scoped or not.
func TestWalkReadsOnlyWhatItsEntryPointsReach(t *testing.T) {
	in := withIsland(fixture(), 300)
	rep := walkScoped(t, &in, Options{})
	if len(rep.Findings) != 1 || rep.Scope != "full" {
		t.Fatalf("want the one finding over the whole index: %+v", rep)
	}
	if in.reads["Definitions"] > 10 || in.reads["EdgesFrom"] > 10 {
		t.Fatalf("read %v; the island of 300 definitions must not be read", in.reads)
	}
	if in.reads["EdgesInto"] != 0 {
		t.Fatalf("a whole-index walk read callers: %v", in.reads)
	}
}

// A diff-scoped walk starts from the entry points that reach a changed
// file, and walks each exactly as a whole-index walk does.
func TestDiffScopeWalksOnlyTheEntryPointsThatReachTheChange(t *testing.T) {
	in := fixture()
	full := analyze(t, in, DefaultRules(), Options{})

	// run/cmd.go holds BuildCmd, which OrderHandler reaches directly and
	// SafeHandler only through its sanitizer: both are walked, and only
	// OrderHandler's path survives, as in the whole-index walk.
	rep := walkScoped(t, &in, Options{}, "run/cmd.go")
	if rep.Scope != "diff" || rep.Sources != 2 || fmt.Sprint(rep.Findings) != fmt.Sprint(full.Findings) {
		t.Fatalf("scoped to run/cmd.go:\n got %+v\nwant the whole-index findings %+v", rep, full.Findings)
	}

	// A changed handler is its own entry point.
	in = fixture()
	if rep = walkScoped(t, &in, Options{}, "api/handler.go"); rep.Sources != 2 {
		t.Fatalf("api/handler.go holds both handlers: walked %d", rep.Sources)
	}

	// A route declared in a changed file makes its handler an entry point,
	// though nothing in the handler's body changed.
	in = fixture()
	if rep = walkScoped(t, &in, Options{}, "api/routes.go"); rep.Sources != 2 || len(rep.Findings) != 1 {
		t.Fatalf("api/routes.go binds both handlers: %+v", rep)
	}
}

// The walk back from a change stops at max_call_depth, as the walk forward
// does: an entry point the change is deeper than that from is not walked,
// because walking it could not reach the change.
func TestDiffScopeStopsAtTheCallDepth(t *testing.T) {
	in := fixture()
	// OrderHandler -> D1 -> D2 -> D3 (deep/d.go).
	in.FilePath[60] = "deep/d.go"
	prev := int64(1)
	for i := int64(1); i <= 3; i++ {
		id := 600 + i
		in.Symbols = append(in.Symbols, fn(id, 60, fmt.Sprintf("D%d", i), fmt.Sprintf("deep/d.go:D%d", i), int(10*i), int(10*i+5)))
		in.Edges = append(in.Edges, call(prev, id, model.ConfidenceHigh))
		prev = id
	}
	in.Symbols = append(in.Symbols, fn(700, 61, "Leaf", "leaf/l.go:Leaf", 1, 2))
	in.FilePath[61] = "leaf/l.go"
	in.Edges = append(in.Edges, call(603, 700, model.ConfidenceHigh))

	if rep := walkScoped(t, &in, Options{MaxCallDepth: 4}, "leaf/l.go"); rep.Sources != 1 {
		t.Fatalf("Leaf is 4 calls from OrderHandler: depth 4 walks it, got %d entry points", rep.Sources)
	}
	rep := walkScoped(t, &in, Options{MaxCallDepth: 3}, "leaf/l.go")
	if rep.Sources != 0 || !strings.Contains(strings.Join(rep.Blindspots, "\n"), "No entry point reaches") {
		t.Fatalf("Leaf is beyond depth 3: want nothing walked, said to be unresolved: %+v", rep)
	}
}

// A change whose callers reach more than maxAffected definitions is walked
// as the whole index, and the answer says so.
func TestDiffScopeFallsBackToTheWholeIndexPastItsBound(t *testing.T) {
	in := fixture()
	in.FilePath[70] = "callers/c.go"
	for i := 0; i <= maxAffected; i++ {
		id := int64(100_000 + i)
		in.Symbols = append(in.Symbols, fn(id, 70, fmt.Sprintf("C%d", i), fmt.Sprintf("callers/c.go:C%d", i), i, i))
		in.Edges = append(in.Edges, call(id, 2, model.ConfidenceHigh)) // each calls BuildCmd
	}
	rep := walkScoped(t, &in, Options{}, "run/cmd.go")
	if rep.Scope != "full" || rep.Sources != 2 || len(rep.Findings) != 1 {
		t.Fatalf("want the whole-index walk: %+v", rep)
	}
	if !strings.Contains(strings.Join(rep.Blindspots, "\n"), "every entry point was walked instead") {
		t.Fatalf("the fallback is not said: %v", rep.Blindspots)
	}
}

// A changed file the index holds nothing for is named, and walks nothing.
func TestDiffScopeNamesChangedFilesTheIndexDoesNotHold(t *testing.T) {
	in := fixture()
	rep := walkScoped(t, &in, Options{}, "README.md", "gone.go", "README.md")
	notes := strings.Join(rep.Blindspots, "\n")
	if rep.Sources != 0 || len(rep.Findings) != 0 || !strings.Contains(notes, "2 changed file(s) hold no definition") ||
		!strings.Contains(notes, "README.md, gone.go") {
		t.Fatalf("want nothing walked and both files named: %+v", rep)
	}
	if fmt.Sprint(rep.Changed) != "[README.md gone.go]" {
		t.Fatalf("changed = %v, want sorted and without repeats", rep.Changed)
	}
}
