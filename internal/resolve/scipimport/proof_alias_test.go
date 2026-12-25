package scipimport

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

const (
	aSend = "scip-typescript npm proj 1.0.0 `src/a.ts`/send()."
	aStop = "scip-typescript npm proj 1.0.0 `src/a.ts`/stop()."
	bSend = "scip-typescript npm proj 1.0.0 `src/b.ts`/send()."
	uCall = "scip-typescript npm proj 1.0.0 `src/calls.ts`/calls()."
)

// aliasCalls are the calls of calls.ts, one per line, each bound by the
// resolver to the definition named in bound at high. What the compiler
// resolved the callee to follows; after is the edges expected on the line once
// its index is imported and the proof applied.
var aliasCalls = []struct {
	line        int
	name, bound string
	compiler    string // a symbol, or "" for no occurrence
	after       string
}{
	{5, "snd", "a.send", aSend, "a.send exact"},      // import { send as snd } from "./a"
	{7, "other", "a.send", bSend, "b.send exact"},    // the import is of b
	{9, "send", "a.send", "local 1", ""},             // a loop variable of line 8
	{14, "inner", "inner", "local 2", "inner exact"}, // the function declared at line 12
	{17, "stop", "a.stop", "local 3", "a.stop high"}, // const { stop } = require("./a") at line 16
	{19, "send", "a.send", "", "a.send high"},        // the compiler says nothing
	{21, "send", "a.send", "local 9", "a.send high"}, // a local no document declares
	{23, "send", "a.send", aSend, "a.send exact"},    // under its own name
}

// TestCompilerSettlesAliasesAndLocals: a call written under an import's alias
// is proven like any other, and a binding the compiler contradicts is
// withdrawn, whether the callee is another definition or a local value. What
// the compiler is silent about, or merely sees through a local, is kept.
func TestCompilerSettlesAliasesAndLocals(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	file := func(path string) int64 {
		id, err := w.AddFile(ctx, &model.File{Path: path, Language: "typescript", ContentHash: "h" + path})
		must(err)
		return id
	}
	ids := map[string]int64{}
	names := map[int64]string{}
	sym := func(key string, fid int64, path, name string, start, end int) {
		id, err := w.AddSymbol(ctx, &model.Symbol{
			FileID: fid, Kind: model.KindFunction, Name: name, FQN: path + ":" + name,
			Range:      model.Range{Start: model.Position{Line: start}, End: model.Position{Line: end, Col: 1}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
		must(err)
		ids[key], names[id] = id, key
	}
	a, b, c := file("src/a.ts"), file("src/b.ts"), file("src/calls.ts")
	sym("a.send", a, "src/a.ts", "send", 1, 1)
	sym("a.stop", a, "src/a.ts", "stop", 2, 2)
	sym("b.send", b, "src/b.ts", "send", 1, 1)
	sym("calls", c, "src/calls.ts", "calls", 4, 40)
	sym("inner", c, "src/calls.ts", "inner", 12, 13)
	must(w.AddImport(ctx, c, registry.Import{Path: "./a", Alias: ".stop", Line: 16}))
	for _, r := range aliasCalls {
		must(w.AddReference(ctx, c, registry.Reference{
			Name: r.name, Kind: "reference.call", Line: r.line, Col: 2, ReceiverKind: model.ReceiverBare, ArgCount: model.ArityUnknown,
		}))
		_, err := w.AddEdge(ctx, &model.Edge{
			SrcID: ids["calls"], DstID: ids[r.bound], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "src/calls.ts", Source: model.SourceSourceCode, Detail: "imported",
				Range: model.Range{Start: model.Position{Line: r.line, Col: 2}, End: model.Position{Line: r.line, Col: 2}}},
		})
		must(err)
	}
	must(w.Flush(ctx))
	must(w.Close())
	must(reg.CommitRun(ctx, run.ID))
	for _, r := range aliasCalls {
		_, err := db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'resolved', resolved_symbol_id = ? WHERE start_line = ?`,
			ids[r.bound], r.line)
		must(err)
	}

	enc := scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart
	fn := func(s, name string) *scippb.SymbolInformation {
		return &scippb.SymbolInformation{Symbol: s, Kind: scippb.SymbolInformation_Function, DisplayName: name}
	}
	calls := &scippb.Document{
		RelativePath: "src/calls.ts", Language: "typescript", PositionEncoding: enc,
		Symbols: []*scippb.SymbolInformation{fn(uCall, "calls"), fn("local 1", "send"), fn("local 2", "inner"), fn("local 3", "stop")},
		Occurrences: []*scippb.Occurrence{
			def(uCall, rng(3, 9, 3, 14), rng(3, 0, 39, 1)),
			def("local 1", rng(7, 13, 7, 17), rng(7, 13, 7, 17)),
			def("local 2", rng(11, 11, 11, 16), rng(11, 2, 12, 3)),
			def("local 3", rng(15, 10, 15, 14), rng(15, 10, 15, 14)),
		},
	}
	for _, r := range aliasCalls {
		if r.compiler != "" {
			l := int32(r.line - 1)
			calls.Occurrences = append(calls.Occurrences, ref(r.compiler, rng(l, 2, l, 2+int32(len(r.name)))))
		}
	}
	docs := []*scippb.Document{
		{
			RelativePath: "src/a.ts", Language: "typescript", PositionEncoding: enc,
			Symbols: []*scippb.SymbolInformation{fn(aSend, "send"), fn(aStop, "stop")},
			Occurrences: []*scippb.Occurrence{
				def(aSend, rng(0, 16, 0, 20), rng(0, 0, 0, 30)), def(aStop, rng(1, 16, 1, 20), rng(1, 0, 1, 30)),
			},
		},
		{
			RelativePath: "src/b.ts", Language: "typescript", PositionEncoding: enc,
			Symbols:     []*scippb.SymbolInformation{fn(bSend, "send")},
			Occurrences: []*scippb.Occurrence{def(bSend, rng(0, 16, 0, 20), rng(0, 0, 0, 30))},
		},
		calls,
	}
	proof := NewProof()
	res, err := NewImporter(reg, run.ID, scip.Options{RepoRoot: "/build/repo"}).Collect(proof).Import(ctx, scipFile(t, docs...))
	must(err)
	if res.Resolutions.Overturned != 1 {
		t.Errorf("Overturned = %d, want the one edge to the wrong definition", res.Resolutions.Overturned)
	}
	_, withdrawn, err := proof.Apply(ctx, reg, run.ID)
	must(err)
	if withdrawn != 1 {
		t.Errorf("withdrawn = %d, want the one edge of the call of a loop variable", withdrawn)
	}

	edges, err := reg.Edges(ctx, run.ID)
	must(err)
	got := map[int][]string{}
	for _, e := range edges {
		if e.Kind == model.EdgeCalls {
			l := e.Evidence.Range.Start.Line
			got[l] = append(got[l], fmt.Sprint(names[e.DstID], " ", e.Confidence))
		}
	}
	for _, r := range aliasCalls {
		slices.Sort(got[r.line])
		if g := strings.Join(got[r.line], ", "); g != r.after {
			t.Errorf("line %d, %s(): edges %q, want %q", r.line, r.name, g, r.after)
		}
	}
	var bound int64
	if err := db.QueryRowContext(ctx, `SELECT resolved_symbol_id FROM symbol_references WHERE start_line = 7`).Scan(&bound); err != nil || names[bound] != "b.send" {
		t.Errorf("the reference at line 7 is bound to %q (%v), want b.send", names[bound], err)
	}
}
