package scipimport

import (
	"context"
	"sort"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/sutrakam/graphlume/internal/engine"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// callerSym is one indexed definition of a callerRepo file: its span as the
// parser records it, 1-based lines and 0-based columns.
type callerSym struct {
	kind                   model.EntityKind
	name                   string
	line, col, eline, ecol int
}

// callerCall is one call the parser recorded.
type callerCall struct {
	name      string
	line, col int
	header    model.HeaderPart
}

// callerRepo indexes one file of definitions and calls, and lib, a file that
// defines the functions they call (one per line, from line 1).
func callerRepo(t *testing.T, path, language string, syms []callerSym, calls []callerCall, lib string, libFns ...string) (*registry.Registry, int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	testDBs.Store(reg, db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	add := func(p string, syms []callerSym) int64 {
		fid, err := w.AddFile(ctx, &model.File{Path: p, Language: language, ContentHash: "h" + p})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range syms {
			if _, err := w.AddSymbol(ctx, &model.Symbol{
				FileID: fid, Kind: s.kind, Name: s.name, FQN: p + ":" + s.name,
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
				Range: model.Range{Start: model.Position{Line: s.line, Col: s.col}, End: model.Position{Line: s.eline, Col: s.ecol}},
			}); err != nil {
				t.Fatal(err)
			}
		}
		return fid
	}
	var libSyms []callerSym
	for i, fn := range libFns {
		libSyms = append(libSyms, callerSym{model.KindFunction, fn, i + 1, 0, i + 1, 30})
	}
	add(lib, libSyms)
	fid := add(path, syms)
	for _, c := range calls {
		if err := w.AddReference(ctx, fid, registry.Reference{
			Name: c.name, Kind: "reference.call", Line: c.line, Col: c.col, ArgCount: model.ArityUnknown, Header: c.header,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'unresolved'`); err != nil {
		t.Fatal(err)
	}
	return reg, run.ID
}

// libDoc is the compiler's view of the library file callerRepo writes.
func libDoc(path, language, prefix string, fns ...string) *scippb.Document {
	d := &scippb.Document{RelativePath: path, Language: language,
		PositionEncoding: scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart}
	for i, fn := range fns {
		sym := prefix + fn + "()."
		d.Symbols = append(d.Symbols, &scippb.SymbolInformation{Symbol: sym, Kind: scippb.SymbolInformation_Function, DisplayName: fn})
		d.Occurrences = append(d.Occurrences, def(sym, rng(int32(i), 0, int32(i), int32(len(fn))), rng(int32(i), 0, int32(i), 30)))
	}
	return d
}

// callEdges lists a run's call edges as "caller -> callee @line confidence",
// the file's synthetic caller written "<file>".
func callEdges(t *testing.T, reg *registry.Registry, runID int64) []string {
	t.Helper()
	rows, err := dbOf(reg).QueryContext(context.Background(), `
		SELECT CASE WHEN s.kind = 'file' THEN '<file>' ELSE s.name END || ' -> ' || d.name
		       || ' @' || e.evidence_line || ' ' || e.confidence
		  FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind = 'CALLS'`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func wantEdges(t *testing.T, got, want []string) {
	t.Helper()
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("call edges:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

const (
	nestPath = "src/nest.ts"
	nestLib  = "src/lib.ts"
	nestPre  = "scip-typescript npm proj 1.0.0 `src/lib.ts`/"
	nestSym  = "scip-typescript npm proj 1.0.0 `src/nest.ts`/"
)

// TestNestedDefinitionIsTheCallerOfACompilerEdge: scip-typescript records an
// extent for `outer` and `Top#m` and none for what is declared inside them, so
// every call below arrives placed in the outer definition. The index holds
// the inner definitions, and each call starts from the innermost one that
// holds it, still exact. The call in an anonymous callback has no definition
// of its own and stays with the function around it.
//
//	 1 export function outer() {
//	 2   function innerDecl() {
//	 3     helper();
//	 4   }
//	 5   const innerArrow = () => {
//	 6     helper();
//	 7   };
//	 8   class Local {
//	 9     run() {
//	10       helper();
//	11     }
//	12   }
//	13   [1].forEach(() => {
//	14     helper();
//	15   });
//	16   helper();
//	17 }
func TestNestedDefinitionIsTheCallerOfACompilerEdge(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	ctx := context.Background()
	reg, runID := callerRepo(t, nestPath, "typescript",
		[]callerSym{
			{model.KindFunction, "outer", 1, 7, 17, 1},
			{model.KindFunction, "innerDecl", 2, 2, 4, 3},
			{model.KindFunction, "innerArrow", 5, 2, 7, 4},
			{model.KindClass, "Local", 8, 2, 12, 3},
			{model.KindMethod, "run", 9, 4, 11, 5},
		},
		[]callerCall{{"helper", 3, 4, 0}, {"helper", 6, 4, 0}, {"helper", 10, 6, 0}, {"helper", 14, 4, 0}, {"helper", 16, 2, 0}},
		nestLib, "helper")

	outer := nestSym + "outer()."
	doc := &scippb.Document{
		RelativePath: nestPath, Language: "typescript", PositionEncoding: scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart,
		Symbols: []*scippb.SymbolInformation{{Symbol: outer, Kind: scippb.SymbolInformation_Function, DisplayName: "outer"}},
		Occurrences: []*scippb.Occurrence{
			def(outer, rng(0, 16, 0, 21), rng(0, 7, 16, 1)),
			ref(nestPre+"helper().", rng(2, 4, 2, 10)),
			ref(nestPre+"helper().", rng(5, 4, 5, 10)),
			ref(nestPre+"helper().", rng(9, 6, 9, 12)),
			ref(nestPre+"helper().", rng(13, 4, 13, 10)),
			ref(nestPre+"helper().", rng(15, 2, 15, 8)),
		},
	}
	res, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).
		Import(ctx, scipFile(t, libDoc(nestLib, "typescript", nestPre, "helper"), doc))
	if err != nil {
		t.Fatal(err)
	}
	if res.Narrowed != 3 {
		t.Errorf("Narrowed = %d, want 3 (innerDecl, innerArrow, run)", res.Narrowed)
	}
	wantEdges(t, callEdges(t, reg, runID), []string{
		"innerDecl -> helper @3 exact",
		"innerArrow -> helper @6 exact",
		"run -> helper @10 exact",
		"outer -> helper @14 exact",
		"outer -> helper @16 exact",
	})
	if bad := outOfRange(t, reg, runID); len(bad) != 0 {
		t.Errorf("call edges whose caller does not hold the call:\n  %s", strings.Join(bad, "\n  "))
	}
}

const (
	hdrPath = "app.py"
	hdrLib  = "lib.py"
	hdrPre  = "scip-python python proj 0.1 lib/"
	hdrSym  = "scip-python python proj 0.1 app/"
)

// TestHeaderCallIsMadeByTheScopeAroundTheDefinition: scip-python's extent of
// a function starts at its first decorator, so a call in a decorator, a
// default value or an annotation arrives placed in the function it is written
// on. Python runs it where the `def` statement is: the module, the class body
// or the enclosing function. Each such call starts from that scope and stays
// exact; the call in each body stays with its function. The endpoint an
// analyser put on the decorator's line is not code that runs and is never the
// caller.
//
//	 1 @route(make())
//	 2 def handler(x=dep()) -> make():
//	 3     return make()
//	 4
//	 5 def outer():
//	 6     @route(make())
//	 7     def inner(x=dep()):
//	 8         return make()
//	 9
//	10 class C:
//	11     @route(make())
//	12     def m(self, x=dep()):
//	13         return make()
func TestHeaderCallIsMadeByTheScopeAroundTheDefinition(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	ctx := context.Background()
	dec, sig := model.HeaderDecorator, model.HeaderSignature
	reg, runID := callerRepo(t, hdrPath, "python",
		[]callerSym{
			// The route analyser's endpoint: the decorator's line, no columns.
			{model.KindEndpoint, "GET /x", 1, 0, 1, 0},
			{model.KindFunction, "handler", 2, 0, 3, 17},
			{model.KindFunction, "outer", 5, 0, 8, 21},
			{model.KindFunction, "inner", 7, 4, 8, 21},
			{model.KindClass, "C", 10, 0, 13, 21},
			{model.KindFunction, "m", 12, 4, 13, 21},
		},
		[]callerCall{
			{"route", 1, 1, dec}, {"make", 1, 7, dec}, {"dep", 2, 14, sig}, {"make", 2, 24, sig}, {"make", 3, 11, 0},
			{"route", 6, 5, dec}, {"make", 6, 11, dec}, {"dep", 7, 16, sig}, {"make", 8, 15, 0},
			{"route", 11, 5, dec}, {"make", 11, 11, dec}, {"dep", 12, 18, sig}, {"make", 13, 15, 0},
		},
		hdrLib, "route", "make", "dep")

	fn := func(sym, name string) *scippb.SymbolInformation {
		return &scippb.SymbolInformation{Symbol: hdrSym + sym, Kind: scippb.SymbolInformation_Function, DisplayName: name}
	}
	call := func(name string, line, col int32) *scippb.Occurrence {
		return ref(hdrPre+name+"().", rng(line, col, line, col+int32(len(name))))
	}
	doc := &scippb.Document{
		RelativePath: hdrPath, Language: "python", PositionEncoding: scippb.PositionEncoding_UTF8CodeUnitOffsetFromLineStart,
		Symbols: []*scippb.SymbolInformation{fn("handler().", "handler"), fn("outer().", "outer"),
			fn("outer().inner().", "inner"), fn("C#", "C"), fn("C#m().", "m")},
		Occurrences: []*scippb.Occurrence{
			// Each extent starts at the decorator above the `def`.
			def(hdrSym+"handler().", rng(1, 4, 1, 11), rng(0, 0, 2, 17)),
			call("route", 0, 1), call("make", 0, 7), call("dep", 1, 14), call("make", 1, 24), call("make", 2, 11),
			def(hdrSym+"outer().", rng(4, 4, 4, 9), rng(4, 0, 7, 21)),
			def(hdrSym+"outer().inner().", rng(6, 8, 6, 13), rng(5, 4, 7, 21)),
			call("route", 5, 5), call("make", 5, 11), call("dep", 6, 16), call("make", 7, 15),
			def(hdrSym+"C#", rng(9, 6, 9, 7), rng(9, 0, 12, 21)),
			def(hdrSym+"C#m().", rng(11, 8, 11, 9), rng(10, 4, 12, 21)),
			call("route", 10, 5), call("make", 10, 11), call("dep", 11, 18), call("make", 12, 15),
		},
	}
	res, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).
		Import(ctx, scipFile(t, libDoc(hdrLib, "python", hdrPre, "route", "make", "dep"), doc))
	if err != nil {
		t.Fatal(err)
	}
	if res.HeaderCalls != 10 {
		t.Errorf("HeaderCalls = %d, want 10", res.HeaderCalls)
	}
	wantEdges(t, callEdges(t, reg, runID), []string{
		"<file> -> route @1 exact", "<file> -> make @1 exact", "<file> -> dep @2 exact", "<file> -> make @2 exact",
		"handler -> make @3 exact",
		"outer -> route @6 exact", "outer -> make @6 exact", "outer -> dep @7 exact",
		"inner -> make @8 exact",
		"C -> route @11 exact", "C -> make @11 exact", "C -> dep @12 exact",
		"m -> make @13 exact",
	})
	if bad := outOfRange(t, reg, runID); len(bad) != 0 {
		t.Errorf("call edges whose caller does not hold the call:\n  %s", strings.Join(bad, "\n  "))
	}
}

// outOfRange lists the call edges whose caller's lines do not hold the call,
// and those that start from a route's endpoint. Both must be none: the caller
// of a call is the definition the call is written in.
func outOfRange(t *testing.T, reg *registry.Registry, runID int64) []string {
	t.Helper()
	rows, err := dbOf(reg).QueryContext(context.Background(), `
		SELECT s.kind || ' ' || s.name || '@' || s.start_line || '-' || s.end_line || ' -> ' || d.name || ' @' || e.evidence_line
		  FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind IN ('CALLS','INSTANTIATES') AND s.kind <> 'file'
		   AND (s.kind = 'endpoint' OR e.evidence_line < s.start_line OR e.evidence_line > max(s.end_line, s.start_line))`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestSameNamedDefinitionsAreToldApartByPosition: a compiler names the two
// `index` functions of one module alike, and their nested `generate`
// functions alike. The import joined each name to the last definition, so the
// calls in the first pair were attributed to, and bound to, the second. Each
// call starts from the definition that holds it and reaches the `generate`
// written beside it.
//
//	1 def index():
//	2     def generate():
//	3         helper()
//	4     return generate()
//	5
//	6 def index():
//	7     def generate():
//	8         helper()
//	9     return generate()
func TestSameNamedDefinitionsAreToldApartByPosition(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	ctx := context.Background()
	reg, runID := callerRepo(t, hdrPath, "python",
		[]callerSym{
			{model.KindFunction, "index", 1, 0, 4, 21},
			{model.KindFunction, "generate", 2, 4, 3, 16},
			{model.KindFunction, "index", 6, 0, 9, 21},
			{model.KindFunction, "generate", 7, 4, 8, 16},
		},
		[]callerCall{{"helper", 3, 8, 0}, {"generate", 4, 11, 0}, {"helper", 8, 8, 0}, {"generate", 9, 11, 0}},
		hdrLib, "helper")
	index, generate := hdrSym+"index().", hdrSym+"index().generate()."
	doc := &scippb.Document{
		RelativePath: hdrPath, Language: "python", PositionEncoding: scippb.PositionEncoding_UTF8CodeUnitOffsetFromLineStart,
		Symbols: []*scippb.SymbolInformation{
			{Symbol: index, Kind: scippb.SymbolInformation_Function, DisplayName: "index"},
			{Symbol: generate, Kind: scippb.SymbolInformation_Function, DisplayName: "generate"},
		},
		Occurrences: []*scippb.Occurrence{
			def(index, rng(0, 4, 0, 9), rng(0, 0, 3, 21)),
			def(generate, rng(1, 8, 1, 16), rng(1, 4, 2, 16)),
			ref(hdrPre+"helper().", rng(2, 8, 2, 14)),
			ref(generate, rng(3, 11, 3, 19)),
			def(index, rng(5, 4, 5, 9), rng(5, 0, 8, 21)),
			def(generate, rng(6, 8, 6, 16), rng(6, 4, 7, 16)),
			ref(hdrPre+"helper().", rng(7, 8, 7, 14)),
			ref(generate, rng(8, 11, 8, 19)),
		},
	}
	if _, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).
		Import(ctx, scipFile(t, libDoc(hdrLib, "python", hdrPre, "helper"), doc)); err != nil {
		t.Fatal(err)
	}
	rows, err := dbOf(reg).QueryContext(ctx, `
		SELECT s.name || '@' || s.start_line || ' -> ' || d.name || '@' || d.start_line || ' @' || e.evidence_line || ' ' || e.confidence
		  FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind = 'CALLS' ORDER BY 1`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	wantEdges(t, got, []string{
		"generate@2 -> helper@1 @3 exact",
		"index@1 -> generate@2 @4 exact",
		"generate@7 -> helper@1 @8 exact",
		"index@6 -> generate@7 @9 exact",
	})
	if bad := outOfRange(t, reg, runID); len(bad) != 0 {
		t.Errorf("call edges whose caller does not hold the call:\n  %s", strings.Join(bad, "\n  "))
	}
}
