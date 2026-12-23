package scip

import (
	"math"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
)

// A column near the top of int32 on a wide line must not wrap to a negative
// byte column.
func TestByteColumnDoesNotOverflow(t *testing.T) {
	line := "é🌍x"
	for _, enc := range []scippb.PositionEncoding{
		scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart,
		scippb.PositionEncoding_UTF32CodeUnitOffsetFromLineStart,
	} {
		m := newColumnMap(enc, line)
		for _, col := range []int32{math.MaxInt32, math.MaxInt32 - 1, math.MaxInt32 - 2} {
			if got := m.byteCol(0, col); got < 0 || got < int32(len(line)) {
				t.Errorf("%s: byteCol(0, %d) = %d, want a non-negative column past the line", enc, col, got)
			}
		}
	}
}

func TestColumnsConvertedOnlyWhenEveryPositionWasMapped(t *testing.T) {
	const utf16Enc = scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart
	base := Options{RepoRoot: "/build/repo", KnownPaths: []string{tsPath}, KeepSites: true}

	t.Run("text shorter than the document", func(t *testing.T) {
		opts := base
		// The stored text stops after the first line, which holds a wide
		// character; the reference on line 2 cannot be converted.
		opts.Text = func(string) (string, bool) { return "export const é = 1\n", true }
		_, st := ingestFixture(t, opts, tsDoc(utf16Enc))
		if st.ColumnsConverted != 0 || st.ColumnsUnconverted != 1 {
			t.Errorf("converted %d unconverted %d, want 0 and 1", st.ColumnsConverted, st.ColumnsUnconverted)
		}
	})
	t.Run("lone carriage returns", func(t *testing.T) {
		opts := base
		opts.Text = func(string) (string, bool) { return strings.ReplaceAll(tsText(), "\n", "\r"), true }
		_, st := ingestFixture(t, opts, tsDoc(utf16Enc))
		if st.ColumnsConverted != 0 || st.ColumnsUnconverted != 1 {
			t.Errorf("converted %d unconverted %d, want 0 and 1", st.ColumnsConverted, st.ColumnsUnconverted)
		}
	})
}

// rawOcc builds an occurrence whose range is written as given, without the
// checks SetSourceRange applies: three values are one line, four are two.
func rawOcc(symbol string, roles int32, r ...int32) *scippb.Occurrence {
	o := &scippb.Occurrence{Symbol: symbol, SymbolRoles: roles}
	if len(r) == 3 {
		o.TypedRange = &scippb.Occurrence_SingleLineRange{SingleLineRange: &scippb.SingleLineRange{
			Line: r[0], StartCharacter: r[1], EndCharacter: r[2]}}
	} else {
		o.TypedRange = &scippb.Occurrence_MultiLineRange{MultiLineRange: &scippb.MultiLineRange{
			StartLine: r[0], StartCharacter: r[1], EndLine: r[2], EndCharacter: r[3]}}
	}
	return o
}

func TestInvalidRangesAreDropped(t *testing.T) {
	doc := serviceDoc()
	doc.Occurrences = append(doc.Occurrences,
		rawOcc(symFmtPrintln, 0, -3, 2, 5),                                                      // negative line
		rawOcc(symFmtPrintln, 0, 15, 9, 4),                                                      // end before start
		rawOcc(symFmtPrintln, 0, 16, 2, 14, 1),                                                  // end line before start line
		rawOcc(goSymbol("internal/svc/Bad#"), int32(scippb.SymbolRole_Definition), 3, -1, 3, 4), // bad definition
	)
	facts, st := ingestFixture(t, Options{RepoRoot: "/build/repo", KnownPaths: knownPaths(), KeepSites: true}, doc)
	svc := factsFor(t, facts, "internal/svc/service.go")
	if len(svc.Relations) != 3 || len(svc.Sites) != 3 {
		t.Errorf("want the 3 valid references, got %d relations %d sites", len(svc.Relations), len(svc.Sites))
	}
	if len(svc.Symbols) != 4 {
		t.Errorf("want 4 symbols, got %d", len(svc.Symbols))
	}
	for _, r := range svc.Relations {
		if r.Evidence.Range.Start.Line < 1 || r.Evidence.Range.Start.Col < 0 {
			t.Errorf("invalid evidence range kept: %+v", r.Evidence.Range)
		}
	}
	for _, s := range svc.Sites {
		if s.Len < 0 || s.Line < 1 {
			t.Errorf("invalid site kept: %+v", s)
		}
	}
	if st.InvalidRanges != 4 {
		t.Errorf("InvalidRanges = %d, want 4", st.InvalidRanges)
	}
}

func TestInvalidEnclosingRangeIsNoBody(t *testing.T) {
	doc := serviceDoc()
	// Run's body becomes inverted; the reference inside it must then fall to
	// the next valid enclosing scope (Service), not to a bogus one.
	for _, o := range doc.Occurrences {
		if o.GetSymbol() == symRun {
			o.TypedEnclosingRange = &scippb.Occurrence_MultiLineEnclosingRange{MultiLineEnclosingRange: &scippb.MultiLineRange{
				StartLine: 18, StartCharacter: 0, EndLine: 13, EndCharacter: 1}}
		}
	}
	facts, _ := ingestFixture(t, Options{RepoRoot: "/build/repo", KnownPaths: knownPaths()}, doc)
	svc := factsFor(t, facts, "internal/svc/service.go")
	for _, r := range svc.Relations {
		if r.DstFQN == symUpdateStatus && r.SrcFQN != symService {
			t.Errorf("reference attributed to %q, want %q", r.SrcFQN, symService)
		}
	}
}

func TestForwardDefinitionWithDefinitionBitIsAReference(t *testing.T) {
	doc := serviceDoc()
	fwd := goSymbol("internal/svc/Elsewhere().")
	o := ref(fwd, rng(3, 0, 3, 9))
	o.SymbolRoles = int32(scippb.SymbolRole_Definition | scippb.SymbolRole_ForwardDefinition)
	doc.Occurrences = append(doc.Occurrences, o)
	facts, st := ingestFixture(t, Options{RepoRoot: "/build/repo", KnownPaths: knownPaths()}, doc)
	svc := factsFor(t, facts, "internal/svc/service.go")
	for _, s := range svc.Symbols {
		if s.FQN == fwd {
			t.Fatalf("a forward definition became a symbol: %+v", s)
		}
	}
	found := false
	for _, r := range svc.Relations {
		found = found || r.DstFQN == fwd
	}
	if !found {
		t.Error("a forward definition did not become a reference")
	}
	if st.Definitions != 3 {
		t.Errorf("Definitions = %d, want 3", st.Definitions)
	}
}

func TestRepeatedDefinitionKeepsEveryBody(t *testing.T) {
	sym := goSymbol("internal/svc/twice().")
	doc := &scippb.Document{
		RelativePath: "internal/svc/service.go", Language: "go",
		Occurrences: []*scippb.Occurrence{
			def(sym, rng(1, 5, 1, 10), rng(1, 0, 4, 1)),
			ref(symFmtPrintln, rng(2, 4, 2, 11)),
			def(sym, rng(6, 5, 6, 10), rng(6, 0, 9, 1)),
			ref(symFmtPrintln, rng(7, 4, 7, 11)),
		},
	}
	facts, st := ingestFixture(t, Options{RepoRoot: "/build/repo", KnownPaths: knownPaths()}, doc)
	f := factsFor(t, facts, "internal/svc/service.go")
	for _, r := range f.Relations {
		if r.SrcFQN != sym {
			t.Errorf("reference at line %d attributed to %q, want %q", r.Evidence.Range.Start.Line, r.SrcFQN, sym)
		}
	}
	if st.FileAnchored != 0 {
		t.Errorf("FileAnchored = %d, want 0", st.FileAnchored)
	}
}
