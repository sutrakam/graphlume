package scipimport

import (
	"context"
	"slices"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// srcSym and srcRef are what the parser recorded in a srcFile: 1-based lines,
// 0-based columns. bound names, as "path:name", the definition the resolver
// bound a call to, which also gets it a high edge.
type srcSym struct {
	kind             model.EntityKind
	name             string
	line, col, eline int
}

type srcRef struct {
	name        string
	line, col   int
	kind, bound string
}

type srcFile struct {
	path, language, text string
	syms                 []srcSym
	refs                 []srcRef
}

// sourceRepo commits a run holding files, their text included, and returns the
// symbols' ids by "path:name" (a repeated name gets "path:name#2" and so on).
func sourceRepo(t *testing.T, files ...srcFile) (*registry.Registry, int64, map[string]int64) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.OpenMemory(ctx)
	must(err)
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	testDBs.Store(reg, db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	must(err)
	w, err := reg.NewWriter(ctx, run.ID)
	must(err)
	ids, fids := map[string]int64{}, map[string]int64{}
	for _, f := range files {
		fid, err := w.AddFile(ctx, &model.File{Path: f.path, Language: f.language, ContentHash: "h" + f.path})
		must(err)
		fids[f.path] = fid
		if f.text != "" {
			must(w.IndexFileText(ctx, fid, f.path, f.text))
		}
		for _, s := range f.syms {
			key := f.path + ":" + s.name
			for n := 2; ids[key] != 0; n++ {
				key = f.path + ":" + s.name + "#" + string(rune('0'+n))
			}
			id, err := w.AddSymbol(ctx, &model.Symbol{
				FileID: fid, Kind: s.kind, Name: s.name, FQN: key,
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
				Range: model.Range{Start: model.Position{Line: s.line, Col: s.col}, End: model.Position{Line: s.eline, Col: 1}},
			})
			must(err)
			ids[key] = id
		}
	}
	type bind struct {
		file, target int64
		line         int
		name         string
	}
	var binds []bind
	for _, f := range files {
		for _, r := range f.refs {
			kind := r.kind
			if kind == "" {
				kind = "reference.call"
			}
			must(w.AddReference(ctx, fids[f.path], registry.Reference{
				Name: r.name, Kind: kind, Line: r.line, Col: r.col, ArgCount: model.ArityUnknown,
			}))
			if r.bound == "" {
				continue
			}
			src := int64(0)
			for _, s := range f.syms {
				if s.line <= r.line && r.line <= s.eline {
					src = ids[f.path+":"+s.name]
				}
			}
			ek := model.EdgeCalls
			for _, g := range files {
				for _, s := range g.syms {
					if g.path+":"+s.name == r.bound && s.kind == model.KindClass {
						ek = model.EdgeInstantiates
					}
				}
			}
			_, err := w.AddEdge(ctx, &model.Edge{
				SrcID: src, DstID: ids[r.bound], Kind: ek, Confidence: model.ConfidenceHigh,
				Evidence: model.Evidence{FilePath: f.path, Source: model.SourceSourceCode, Detail: "resolver",
					Range: model.Range{Start: model.Position{Line: r.line, Col: r.col}, End: model.Position{Line: r.line, Col: r.col}}},
			})
			must(err)
			binds = append(binds, bind{fids[f.path], ids[r.bound], r.line, r.name})
		}
	}
	must(w.Flush(ctx))
	must(w.Close())
	must(reg.CommitRun(ctx, run.ID))
	_, err = db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'unresolved'`)
	must(err)
	for _, b := range binds {
		_, err := db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'resolved', resolved_symbol_id = ?
			WHERE file_id = ? AND start_line = ? AND name = ?`, b.target, b.file, b.line, b.name)
		must(err)
	}
	return reg, run.ID, ids
}

// importAll imports docs, applies the proof and withdraws what the compiler
// contradicts, as a compiler pass does.
func importAll(t *testing.T, reg *registry.Registry, runID int64, docs ...*scippb.Document) ImportResult {
	t.Helper()
	return importIndex(t, reg, runID, scipFile(t, docs...))
}

func importIndex(t *testing.T, reg *registry.Registry, runID int64, index string) ImportResult {
	t.Helper()
	ctx := context.Background()
	proof := NewProof()
	res, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).Collect(proof).Import(ctx, index)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if _, _, err := proof.Apply(ctx, reg, runID); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if _, _, err := reg.WithdrawContradictedCalls(ctx, runID); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	return res
}

// allEdges lists a run's edges as "KIND source -> target @line confidence",
// each symbol written as its FQN.
func allEdges(t *testing.T, reg *registry.Registry, runID int64) []string {
	t.Helper()
	rows, err := dbOf(reg).QueryContext(context.Background(), `
		SELECT e.kind || ' ' || s.fqn || ' -> ' || d.fqn || ' @' || e.evidence_line || ' ' || e.confidence
		  FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ?`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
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
	slices.Sort(out)
	return out
}

func wantAllEdges(t *testing.T, reg *registry.Registry, runID int64, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := allEdges(t, reg, runID); !slices.Equal(got, want) {
		t.Errorf("edges:\n got %q\nwant %q", got, want)
	}
}

const (
	jApi  = "semanticdb maven . . api/Event#"
	jImpl = "semanticdb maven . . impl/Event#"
	jUse  = "semanticdb maven . . impl/Use#"
	jInit = "`<init>`()."
)

// javaClass is scip-java's document of a class nobody wrote a constructor for:
// the implicit one is defined at the class's own name.
func javaClass(path, sym string) *scippb.Document {
	return &scippb.Document{RelativePath: path, Language: "java",
		Symbols: []*scippb.SymbolInformation{
			{Symbol: sym, Kind: scippb.SymbolInformation_Class, DisplayName: "Event"},
			{Symbol: sym + jInit, Kind: scippb.SymbolInformation_Constructor, DisplayName: "<init>"},
		},
		Occurrences: []*scippb.Occurrence{
			def(sym, rng(1, 13, 1, 18), rng(1, 0, 1, 21)),
			def(sym+jInit, rng(1, 13, 1, 18), rng(1, 0, 1, 21)),
		}}
}

// TestConstructionIsOfTheClassConstructed: a variable's type and the class
// constructed for it can be two classes of one name. The compiler names the
// constructor, `<init>`, and the edge is to its class; the type written before
// the call is not what is called.
func TestConstructionIsOfTheClassConstructed(t *testing.T) {
	class := func(path string) srcFile {
		return srcFile{path: path, language: "java", syms: []srcSym{{model.KindClass, "Event", 2, 0, 2}}}
	}
	//	3:  void run() {
	//	4:    api.Event e = new Event();
	//	5:    Event f = new Event();
	//	6:  }
	reg, runID, _ := sourceRepo(t, class("api/Event.java"), class("impl/Event.java"), srcFile{
		path: "impl/Use.java", language: "java",
		syms: []srcSym{{model.KindClass, "Use", 2, 0, 7}, {model.KindMethod, "run", 3, 2, 6}},
		refs: []srcRef{{name: "Event", line: 4, col: 22, bound: "impl/Event.java:Event"}, {name: "Event", line: 5, col: 18, bound: "impl/Event.java:Event"}},
	})
	use := &scippb.Document{RelativePath: "impl/Use.java", Language: "java",
		Symbols: []*scippb.SymbolInformation{
			{Symbol: jUse, Kind: scippb.SymbolInformation_Class, DisplayName: "Use"},
			{Symbol: jUse + "run().", Kind: scippb.SymbolInformation_Method, DisplayName: "run"},
		},
		Occurrences: []*scippb.Occurrence{
			def(jUse, rng(1, 6, 1, 9), rng(1, 0, 6, 1)),
			def(jUse+"run().", rng(2, 7, 2, 10), rng(2, 2, 5, 3)),
			ref(jApi, rng(3, 8, 3, 13)), ref(jImpl+jInit, rng(3, 22, 3, 27)),
			ref(jImpl, rng(4, 4, 4, 9)), ref(jImpl+jInit, rng(4, 18, 4, 23)),
		}}
	importAll(t, reg, runID, javaClass("api/Event.java", jApi), javaClass("impl/Event.java", jImpl), use)
	const run = "impl/Use.java:run -> "
	wantAllEdges(t, reg, runID,
		"REFERENCES "+run+"api/Event.java:Event @4 exact",
		"INSTANTIATES "+run+"impl/Event.java:Event @4 exact",
		"REFERENCES "+run+"impl/Event.java:Event @5 exact",
		"INSTANTIATES "+run+"impl/Event.java:Event @5 exact")
}

// TestTypeBeforeAnUnresolvedConstructionIsNotCalled: the class constructed is
// not in the index, and the one name on the line that is stands left of the
// call: it is neither called nor what the call is bound to.
func TestTypeBeforeAnUnresolvedConstructionIsNotCalled(t *testing.T) {
	reg, runID, _ := sourceRepo(t,
		srcFile{path: "api/Event.java", language: "java", syms: []srcSym{{model.KindClass, "Event", 2, 0, 2}}},
		srcFile{path: "impl/Use.java", language: "java", syms: []srcSym{{model.KindMethod, "run", 3, 2, 6}},
			refs: []srcRef{{name: "Event", line: 4, col: 22}}})
	importAll(t, reg, runID, javaClass("api/Event.java", jApi), &scippb.Document{RelativePath: "impl/Use.java", Language: "java",
		Symbols: []*scippb.SymbolInformation{{Symbol: jUse + "run().", Kind: scippb.SymbolInformation_Method, DisplayName: "run"}},
		Occurrences: []*scippb.Occurrence{
			def(jUse+"run().", rng(2, 7, 2, 10), rng(2, 2, 5, 3)),
			ref(jApi, rng(3, 8, 3, 13)), ref("semanticdb maven lib 1.0 lib/Event#"+jInit, rng(3, 22, 3, 27)),
		}})
	wantAllEdges(t, reg, runID, "REFERENCES impl/Use.java:run -> api/Event.java:Event @4 exact")
	var bound int
	if err := dbOf(reg).QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM symbol_references WHERE resolution = 'resolved'`).Scan(&bound); err != nil {
		t.Fatal(err)
	}
	if bound != 0 {
		t.Error("the construction was bound to the type of the variable")
	}
}

// TestConstructorDelegationReachesTheConstructor: `this(...)` names the
// constructor, not the class.
func TestConstructorDelegationReachesTheConstructor(t *testing.T) {
	//	2: class Event {
	//	3:   Event() { this(1); }
	//	4:   Event(int n) {}
	//	5: }
	reg, runID, _ := sourceRepo(t, srcFile{path: "api/Event.java", language: "java", syms: []srcSym{
		{model.KindClass, "Event", 2, 0, 5}, {model.KindMethod, "Event", 3, 2, 3}, {model.KindMethod, "Event", 4, 2, 4}}})
	two := jApi + "`<init>`(+1)."
	importAll(t, reg, runID, &scippb.Document{RelativePath: "api/Event.java", Language: "java",
		Symbols: []*scippb.SymbolInformation{
			{Symbol: jApi, Kind: scippb.SymbolInformation_Class, DisplayName: "Event"},
			{Symbol: jApi + jInit, Kind: scippb.SymbolInformation_Constructor, DisplayName: "<init>"},
			{Symbol: two, Kind: scippb.SymbolInformation_Constructor, DisplayName: "<init>"},
		},
		Occurrences: []*scippb.Occurrence{
			def(jApi, rng(1, 6, 1, 11), rng(1, 0, 4, 1)),
			def(jApi+jInit, rng(2, 2, 2, 7), rng(2, 2, 2, 22)),
			def(two, rng(3, 2, 3, 7), rng(3, 2, 3, 17)),
			ref(two, rng(2, 12, 2, 16)),
		}})
	wantAllEdges(t, reg, runID, "REFERENCES api/Event.java:Event#2 -> api/Event.java:Event#3 @3 exact")
}

// TestAnnotatedOverloadsAreJoinedByTheirHeader: the parser's definition starts
// at the annotation and the compiler's at the name, and with two of the name
// in the file the name alone tells nothing.
func TestAnnotatedOverloadsAreJoinedByTheirHeader(t *testing.T) {
	const text = `package impl;
class Use {
  @Named({"a;b", "c"}) // the first
  public void send(int n) { }
  @Override
  @Deprecated public
  void send(String s) {
    send(1);
    Object send = null;
  }
}
`
	reg, runID, _ := sourceRepo(t, srcFile{path: "impl/Use.java", language: "java", text: text,
		syms: []srcSym{{model.KindClass, "Use", 2, 0, 11}, {model.KindMethod, "send", 3, 2, 4}, {model.KindMethod, "send", 5, 2, 10}},
		refs: []srcRef{{name: "send", line: 8, col: 4}}})
	one, two, field := jUse+"send().", jUse+"send(+1).", jUse+"send."
	res := importAll(t, reg, runID, &scippb.Document{RelativePath: "impl/Use.java", Language: "java",
		Symbols: []*scippb.SymbolInformation{
			{Symbol: jUse, Kind: scippb.SymbolInformation_Class, DisplayName: "Use"},
			{Symbol: one, Kind: scippb.SymbolInformation_Method, DisplayName: "send"},
			{Symbol: two, Kind: scippb.SymbolInformation_Method, DisplayName: "send"},
			{Symbol: field, Kind: scippb.SymbolInformation_Field, DisplayName: "send"},
		},
		Occurrences: []*scippb.Occurrence{
			def(jUse, rng(1, 6, 1, 9), rng(1, 0, 10, 1)),
			def(one, rng(3, 14, 3, 18), rng(2, 2, 3, 29)),
			def(two, rng(6, 7, 6, 11), rng(4, 2, 9, 3)),
			def(field, rng(8, 11, 8, 15), rng(8, 4, 8, 23)),
			ref(one, rng(7, 4, 7, 8)),
		}})
	wantAllEdges(t, reg, runID, "CALLS impl/Use.java:send#2 -> impl/Use.java:send @8 exact")
	// The one written inside the body is declared by neither header.
	if res.SymbolsMatched != 3 || res.SymbolsUnmatched != 1 {
		t.Errorf("%d matched and %d not, want 3 and 1", res.SymbolsMatched, res.SymbolsUnmatched)
	}
}

func TestInHeader(t *testing.T) {
	for text, want := range map[string]bool{
		"":                               true,
		"@Override\n  ":                  true,
		"@A(b = \"{;\", c = {1, 2})\n":   true,
		"/* { */ // ;\n":                 true,
		"@A(\n":                          false,
		"/* open\n":                      false,
		"void send() {\n":                false,
		"int a;\n":                       false,
		"Runnable send =\n":              false,
		"[Obsolete(@\"C:\\\")]\n":        true,
		"@Doc(\"\"\"\n } \" \"\"\")\n":   true,
		"abstract void send();\n  int\n": false,
	} {
		if got := inHeader(text, false); got != want {
			t.Errorf("inHeader(%q) = %v, want %v", text, got, want)
		}
	}
	if !inHeader("template <class T = int>\n#if A { ;\nstatic\n", true) {
		t.Error("a template's default and a preprocessor line end no C++ header")
	}
}

// bare is a definition as an indexer that records no extents writes it.
func bare(symbol string, name scippb.Range) *scippb.Occurrence {
	o := &scippb.Occurrence{Symbol: symbol, SymbolRoles: int32(scippb.SymbolRole_Definition)}
	o.SetSourceRange(name)
	return o
}

// clangRepo is a project of three C++ files and the index scip-clang 0.4.1
// wrote for it, transcribed. other.cpp is not in the compilation database, and
// win is defined under `#ifdef _WIN32`: the calls of uncovered and win come
// back as references to symbols no document defines, like std::abs would.
//
//	lib.cpp:3: int win(int x) { return x; }       (under #ifdef _WIN32)
//	lib.cpp:5: int covered(int x) { return x + 1; }
//	main.cpp:3: int use(int n) {
//	main.cpp:4:   int a = win(n);
//	main.cpp:5:   int b = covered(n);
//	main.cpp:6:   int c = uncovered(n);
//	main.cpp:7:   return gone(a + b + c);
//	main.cpp:8: }
func clangRepo(t *testing.T) (*registry.Registry, int64) {
	call := func(name string, line, col int, bound string) srcRef {
		return srcRef{name: name, line: line, col: col, bound: bound}
	}
	reg, runID, _ := sourceRepo(t,
		srcFile{path: "lib.cpp", language: "cpp", syms: []srcSym{{model.KindFunction, "win", 3, 0, 3}, {model.KindFunction, "covered", 5, 0, 5}, {model.KindFunction, "stray", 6, 0, 6}}},
		srcFile{path: "other.cpp", language: "cpp", syms: []srcSym{{model.KindFunction, "uncovered", 2, 0, 2}}},
		srcFile{path: "main.cpp", language: "cpp", syms: []srcSym{{model.KindFunction, "use", 3, 0, 8}},
			refs: []srcRef{call("win", 4, 10, "lib.cpp:win"), call("covered", 5, 10, "lib.cpp:covered"),
				call("uncovered", 6, 10, "other.cpp:uncovered"), call("gone", 7, 9, "lib.cpp:stray")}})
	return reg, runID
}

func clangDocs() []*scippb.Document {
	const pre, h = "cxx . . $ ", "(7864480464b09eea)."
	return []*scippb.Document{
		{RelativePath: "lib.cpp", Language: "CPP", Symbols: []*scippb.SymbolInformation{{Symbol: pre + "covered" + h}, {Symbol: pre + "stray" + h}},
			Occurrences: []*scippb.Occurrence{bare(pre+"covered"+h, rng(4, 4, 4, 11)), bare(pre+"stray"+h, rng(5, 4, 5, 9))}},
		{RelativePath: "main.cpp", Language: "CPP", Symbols: []*scippb.SymbolInformation{{Symbol: pre + "use" + h}},
			Occurrences: []*scippb.Occurrence{
				bare(pre+"use"+h, rng(2, 4, 2, 7)),
				ref(pre+"uncovered"+h, rng(5, 10, 5, 19)), ref(pre+"covered"+h, rng(4, 10, 4, 17)),
				ref(pre+"win"+h, rng(3, 10, 3, 13)), ref(pre+"gone"+h, rng(6, 9, 6, 13)),
			}},
	}
}

// TestCodeTheCompilerDidNotReadIsNotOutside: what scip-clang writes for a call
// of a function it did not compile is what it writes for a library's, so the
// edge to the repository's own is kept while the index holds one unread. A
// call into a file it did read is proven, though the indexer records no extent
// to say which function makes it.
func TestCodeTheCompilerDidNotReadIsNotOutside(t *testing.T) {
	reg, runID := clangRepo(t)
	importAll(t, reg, runID, clangDocs()...)
	wantAllEdges(t, reg, runID,
		"CALLS main.cpp:use -> lib.cpp:win @4 high",
		"CALLS main.cpp:use -> lib.cpp:covered @5 exact",
		"CALLS main.cpp:use -> other.cpp:uncovered @6 high",
		"CALLS main.cpp:use -> lib.cpp:stray @7 high")
	rows, err := dbOf(reg).QueryContext(context.Background(), `SELECT name FROM symbol_references WHERE resolution_source = ? ORDER BY name`, registry.ResolutionSourceRuledOut)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var ruled []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		ruled = append(ruled, n)
	}
	// Nothing in the repository is called gone: that one is a library's.
	if !slices.Equal(ruled, []string{"gone"}) {
		t.Errorf("ruled out %q, want only gone", ruled)
	}
}

// TestUseWithoutAnExtentIsPlacedByTheIndex: scip-dotnet records no extents and
// gives a property and its type no call beside them. A use inside a definition
// both sides know starts there, exactly; one inside a definition the compiler
// names and the index does not hold is only the index's guess.
func TestUseWithoutAnExtentIsPlacedByTheIndex(t *testing.T) {
	//	1: using App;
	//	2: class Shop {
	//	3:   Item First { get; set; }
	//	4:   int Total() {
	//	5:     return First.Price;
	//	6:   }
	//	7:   void Sell() {
	//	8:     Total();
	//	9:   }
	//	10:  void Odd() {
	//	11:    void inner() {
	//	12:      Total(); } } }
	const pre = "scip-dotnet nuget . . App/"
	reg, runID, _ := sourceRepo(t,
		srcFile{path: "Item.cs", language: "c_sharp", syms: []srcSym{{model.KindClass, "Item", 1, 0, 3}, {model.KindField, "Price", 2, 2, 2}}},
		srcFile{path: "Shop.cs", language: "c_sharp",
			syms: []srcSym{{model.KindClass, "Shop", 2, 0, 12}, {model.KindField, "First", 3, 2, 3}, {model.KindMethod, "Total", 4, 2, 6},
				{model.KindMethod, "Sell", 7, 2, 9}, {model.KindMethod, "Odd", 10, 2, 12}},
			refs: []srcRef{{name: "Total", line: 8, col: 4}, {name: "Total", line: 12, col: 6}}})
	importAll(t, reg, runID,
		&scippb.Document{RelativePath: "Item.cs", Language: "C#", Occurrences: []*scippb.Occurrence{
			bare(pre+"Item#", rng(0, 6, 0, 10)), bare(pre+"Item#Price.", rng(1, 6, 1, 11))}},
		&scippb.Document{RelativePath: "Shop.cs", Language: "C#", Occurrences: []*scippb.Occurrence{
			ref(pre+"Item#", rng(0, 6, 0, 9)), // outside every definition, and no reference to the parser
			bare(pre+"Shop#", rng(1, 6, 1, 10)), bare(pre+"Shop#First.", rng(2, 7, 2, 12)),
			ref(pre+"Item#", rng(2, 2, 2, 6)),
			bare(pre+"Shop#Total().", rng(3, 6, 3, 11)),
			ref(pre+"Shop#First.", rng(4, 11, 4, 16)), ref(pre+"Item#Price.", rng(4, 17, 4, 22)),
			bare(pre+"Shop#Sell().", rng(6, 7, 6, 11)), ref(pre+"Shop#Total().", rng(7, 4, 7, 9)),
			bare(pre+"Shop#Odd().", rng(9, 7, 9, 10)), bare(pre+"Shop#Odd().inner().", rng(10, 9, 10, 14)),
			ref(pre+"Shop#Total().", rng(11, 6, 11, 11)),
		}})
	wantAllEdges(t, reg, runID,
		"REFERENCES Shop.cs:First -> Item.cs:Item @3 exact",
		"REFERENCES Shop.cs:Total -> Shop.cs:First @5 exact",
		"REFERENCES Shop.cs:Total -> Item.cs:Price @5 exact",
		"CALLS Shop.cs:Sell -> Shop.cs:Total @8 exact",
		"CALLS Shop.cs:Odd -> Shop.cs:Total @12 high")
}
