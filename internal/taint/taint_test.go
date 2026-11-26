package taint

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func fn(id, file int64, name, fqn string, start, end int) model.Symbol {
	return model.Symbol{ID: id, FileID: file, Kind: model.KindFunction, Name: name, FQN: fqn,
		Range: model.Range{Start: model.Position{Line: start}, End: model.Position{Line: end}}}
}

func call(src, dst int64, c model.Confidence) model.Edge {
	return model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeCalls, Confidence: c}
}

// fixture: a route bound to OrderHandler, which reaches exec.Command through
// BuildCmd on compiler-proven edges; SafeHandler goes through SanitizeInput.
func fixture() Input {
	files := map[int64]string{1: "api/handler.go", 2: "run/cmd.go", 3: "api/routes.go"}
	return Input{
		FilePath: files,
		Symbols: []model.Symbol{
			fn(1, 1, "OrderHandler", "api/handler.go:OrderHandler", 10, 20),
			fn(2, 2, "BuildCmd", "run/cmd.go:BuildCmd", 5, 15),
			fn(4, 1, "SafeHandler", "api/handler.go:SafeHandler", 30, 40),
			fn(5, 1, "SanitizeInput", "api/handler.go:SanitizeInput", 50, 60),
			fn(6, 1, "LoopA", "api/handler.go:LoopA", 70, 75),
			fn(7, 1, "LoopB", "api/handler.go:LoopB", 80, 85),
			{ID: 9, FileID: 3, Kind: model.KindEndpoint, Name: "POST /orders", FQN: "api/routes.go#POST /orders"},
			{ID: 10, FileID: 3, Kind: model.KindEndpoint, Name: "POST /safe", FQN: "api/routes.go#POST /safe"},
		},
		Edges: []model.Edge{
			{SrcID: 9, DstID: 1, Kind: model.EdgeExposes, Confidence: model.ConfidenceHigh},
			{SrcID: 10, DstID: 4, Kind: model.EdgeExposes, Confidence: model.ConfidenceHigh},
			call(1, 2, model.ConfidenceExact),
			call(4, 5, model.ConfidenceExact),
			call(5, 2, model.ConfidenceExact),
			call(1, 6, model.ConfidenceHigh),
			call(6, 7, model.ConfidenceHigh),
			call(7, 6, model.ConfidenceHigh),
		},
		Sites: []CallSite{{File: "run/cmd.go", Line: 9, Name: "Command", Receiver: "exec"}},
	}
}

func TestTaintFindsAPathAndHonoursSanitizers(t *testing.T) {
	rep := Analyze(context.Background(), fixture(), DefaultRules(), Options{})
	if len(rep.Findings) != 1 {
		t.Fatalf("want 1 finding (SanitizeInput cuts SafeHandler's path), got %d: %+v", len(rep.Findings), rep.Findings)
	}
	f := rep.Findings[0]
	if f.RuleID != "cmd-injection" || f.Path[0].Symbol != "OrderHandler" || f.Path[len(f.Path)-1].Symbol != "exec.Command" {
		t.Fatalf("unexpected finding: %+v", f)
	}
	if rep.Sources != 2 {
		t.Fatalf("sources = %d, want the 2 route-bound handlers", rep.Sources)
	}
}

// Every edge on the path is compiler-proven, and the finding is still not
// exact: a call path is an inference, and a sink matched on a call's text is
// medium at most.
func TestTaintNeverClaimsExact(t *testing.T) {
	in := fixture()
	// A sink that is a definition in this repository, reached on exact edges.
	in.Symbols = append(in.Symbols, fn(20, 2, "ExecSQL", "run/cmd.go:Store.ExecSQL", 30, 40))
	in.Edges = append(in.Edges, call(1, 20, model.ConfidenceExact))
	rules := append(DefaultRules(), Rule{ID: "custom", Severity: "high", Sinks: []string{"run.Store.ExecSQL"}})
	rep := Analyze(context.Background(), in, rules, Options{})
	if len(rep.Findings) == 0 {
		t.Fatal("want findings")
	}
	var sawCustom bool
	for _, f := range rep.Findings {
		if f.Confidence == string(model.ConfidenceExact) {
			t.Errorf("finding claims exact: %+v", f)
		}
		if f.RuleID == "custom" {
			sawCustom = true
			if f.Confidence != string(Ceiling) {
				t.Errorf("custom sink on exact edges: confidence %s, want the %s ceiling", f.Confidence, Ceiling)
			}
		}
		if f.RuleID == "cmd-injection" && f.Confidence != string(model.ConfidenceMedium) {
			t.Errorf("text-matched sink: confidence %s, want medium", f.Confidence)
		}
	}
	if !sawCustom {
		t.Fatalf("the qualified in-repository sink was not found: %+v", rep.Findings)
	}
}

// Only CALLS edges carry a path: CONTAINS, TESTED_BY and DOCUMENTS do not.
func TestTaintFollowsCallsOnly(t *testing.T) {
	in := fixture()
	in.Edges = []model.Edge{
		{SrcID: 9, DstID: 1, Kind: model.EdgeExposes, Confidence: model.ConfidenceHigh},
		{SrcID: 1, DstID: 2, Kind: model.EdgeContains, Confidence: model.ConfidenceHigh},
		{SrcID: 1, DstID: 2, Kind: model.EdgeTestedBy, Confidence: model.ConfidenceHigh},
		{SrcID: 1, DstID: 2, Kind: model.EdgeDocuments, Confidence: model.ConfidenceHigh},
		{SrcID: 1, DstID: 2, Kind: model.EdgeReferences, Confidence: model.ConfidenceHigh},
	}
	if rep := Analyze(context.Background(), in, DefaultRules(), Options{}); len(rep.Findings) != 0 {
		t.Fatalf("a non-CALLS edge carried a path: %+v", rep.Findings)
	}
}

// A sink is a qualified name: a definition merely named Command, or a call
// to some other package's Command, is not exec.Command, and neither is a
// name that only contains a sink's words.
func TestTaintSinksAreFullyQualified(t *testing.T) {
	in := fixture()
	in.Sites = []CallSite{
		{File: "run/cmd.go", Line: 9, Name: "Command", Receiver: "cobra"},
		{File: "run/cmd.go", Line: 10, Name: "ExecCommandLater", Receiver: ""},
	}
	in.Symbols = append(in.Symbols, fn(30, 2, "Command", "run/cmd.go:Command", 20, 25))
	in.Edges = append(in.Edges, call(1, 30, model.ConfidenceExact))
	if rep := Analyze(context.Background(), in, DefaultRules(), Options{}); len(rep.Findings) != 0 {
		t.Fatalf("an unqualified or wrongly qualified name matched a sink: %+v", rep.Findings)
	}
}

// Each entry point has its own budget: a first handler with a huge call tree
// must not starve a second one whose path is short.
func TestTaintBudgetIsPerSource(t *testing.T) {
	in := fixture()
	// Handler 1 (lower ID, walked first) fans out to 500 definitions.
	for i := int64(0); i < 500; i++ {
		id := 1000 + i
		in.Symbols = append(in.Symbols, fn(id, 1, fmt.Sprintf("Leaf%d", i), fmt.Sprintf("api/handler.go:Leaf%d", i), 200+int(i), 200+int(i)))
		in.Edges = append(in.Edges, call(1, id, model.ConfidenceHigh))
	}
	// A third handler whose own path to the sink is two hops.
	in.Symbols = append(in.Symbols,
		fn(50, 1, "LateHandler", "api/handler.go:LateHandler", 900, 910),
		model.Symbol{ID: 51, FileID: 3, Kind: model.KindEndpoint, Name: "POST /late"})
	in.Edges = append(in.Edges,
		model.Edge{SrcID: 51, DstID: 50, Kind: model.EdgeExposes, Confidence: model.ConfidenceHigh},
		call(50, 2, model.ConfidenceHigh))
	rep := Analyze(context.Background(), in, DefaultRules(), Options{MaxStatesPerSource: 50})
	var late bool
	for _, f := range rep.Findings {
		if f.Path[0].Symbol == "LateHandler" {
			late = true
		}
	}
	if !late {
		t.Fatalf("LateHandler's short path was starved by OrderHandler's budget: %+v", rep.Findings)
	}
	if !strings.Contains(strings.Join(rep.Blindspots, "\n"), "max_states_per_source") {
		t.Fatalf("the exhausted budget is not reported: %v", rep.Blindspots)
	}
}

// What the analysis cannot see is said: no entry points, and dynamic calls.
func TestTaintReportsBlindspots(t *testing.T) {
	in := fixture()
	in.Edges = in.Edges[2:] // no route bindings
	rep := Analyze(context.Background(), in, DefaultRules(), Options{})
	if len(rep.Findings) != 0 || !strings.Contains(strings.Join(rep.Blindspots, "\n"), "No entry points") {
		t.Fatalf("no entry points must be a blindspot, not a clean result: %+v", rep)
	}

	in = fixture()
	in.Sites = append(in.Sites, CallSite{File: "api/handler.go", Line: 12, Name: "MethodByName", Receiver: "v"})
	rep = Analyze(context.Background(), in, DefaultRules(), Options{})
	if !strings.Contains(strings.Join(rep.Blindspots, "\n"), "Dynamic call MethodByName at api/handler.go:12") {
		t.Fatalf("a dynamic call on a walked path is not reported: %v", rep.Blindspots)
	}
}

// The same input gives the same report, and a cycle terminates.
func TestTaintIsDeterministic(t *testing.T) {
	first := fmt.Sprintf("%+v", Analyze(context.Background(), fixture(), DefaultRules(), Options{}))
	for i := 0; i < 20; i++ {
		in := fixture()
		// Reverse the edges: input order must not change the answer.
		for l, r := 0, len(in.Edges)-1; l < r; l, r = l+1, r-1 {
			in.Edges[l], in.Edges[r] = in.Edges[r], in.Edges[l]
		}
		if got := fmt.Sprintf("%+v", Analyze(context.Background(), in, DefaultRules(), Options{})); got != first {
			t.Fatalf("run %d differs:\n%s\nvs\n%s", i, got, first)
		}
	}
}
