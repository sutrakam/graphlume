package scip

import (
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	scippb "github.com/scip-code/scip/bindings/go/scip"
)

func u16(s string) int32 { return int32(len(utf16.Encode([]rune(s)))) }

func TestByteColumnsFromUTF16(t *testing.T) {
	wide := "  const s = \"héllo 🌍\"; greet(s)\r"
	text := "plain line\n" + wide + "\nlast\n"
	m := newColumnMap(scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart, text)
	if m == nil {
		t.Fatal("a text with a non-ASCII line got no column map")
	}
	b := strings.Index(wide, "greet")
	emoji := strings.Index(wide, "🌍")
	for _, tc := range []struct {
		name            string
		line, col, want int32
	}{
		{"an ASCII line is left as it is", 0, 5, 5},
		{"a column before any wide character is the same in both units", 1, 3, 3},
		{"a column after é and an astral character moves to its byte", 1, u16(wide[:b]), int32(b)},
		{"a column inside a surrogate pair moves to the next character", 1, u16(wide[:emoji]) + 1, int32(emoji + 4)},
		{"a column past the end of the line keeps its excess", 1, u16(wide) + 3, int32(len(wide)) + 3},
		{"a line past the end of the text is left as it is", 9, 7, 7},
		{"column zero is zero", 1, 0, 0},
	} {
		if got := m.byteCol(tc.line, tc.col); got != tc.want {
			t.Errorf("%s: byteCol(%d, %d) = %d, want %d", tc.name, tc.line, tc.col, got, tc.want)
		}
	}
}

func TestByteColumnsFromUTF32(t *testing.T) {
	line := "ñandú 🌍 x"
	m := newColumnMap(scippb.PositionEncoding_UTF32CodeUnitOffsetFromLineStart, line)
	b := strings.Index(line, "x")
	if got := m.byteCol(0, int32(utf8.RuneCountInString(line[:b]))); got != int32(b) {
		t.Errorf("byteCol = %d, want %d", got, b)
	}
}

func TestASCIITextNeedsNoColumnMap(t *testing.T) {
	if m := newColumnMap(scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart, "a\nb c\n"); m != nil {
		t.Errorf("an all-ASCII text got a column map: %+v", m)
	}
	var m *columnMap
	if got := m.byteCol(0, 4); got != 4 {
		t.Errorf("a nil map changed a column: %d", got)
	}
	if got := m.rng(rng(1, 2, 1, 5)); got != rng(1, 2, 1, 5) {
		t.Errorf("a nil map changed a range: %+v", got)
	}
}

const (
	tsPath   = "src/app.ts"
	symGreet = "scip-typescript npm example 1.0.0 src/`app.ts`/greet()."
	symTSRun = "scip-typescript npm example 1.0.0 src/`app.ts`/run()."
)

const tsWideLine = "  const s = \"héllo wörld 🌍\"; greet(s)"

func tsText() string {
	return "export function greet(s: string) { return s }\nexport function run() {\n" + tsWideLine + "\n}\n"
}

func tsDoc(enc scippb.PositionEncoding) *scippb.Document {
	at := u16(tsWideLine[:strings.Index(tsWideLine, "greet(")])
	return &scippb.Document{
		RelativePath: tsPath, Language: "typescript", PositionEncoding: enc,
		Symbols: []*scippb.SymbolInformation{
			{Symbol: symGreet, Kind: scippb.SymbolInformation_Function, DisplayName: "greet"},
			{Symbol: symTSRun, Kind: scippb.SymbolInformation_Function, DisplayName: "run"},
		},
		Occurrences: []*scippb.Occurrence{
			def(symGreet, rng(0, 16, 0, 21), rng(0, 0, 0, 46)),
			def(symTSRun, rng(1, 16, 1, 19), rng(1, 0, 3, 1)),
			ref(symGreet, rng(2, at, 2, at+5)),
		},
	}
}

func greetRef(t *testing.T, facts []FileFacts) (Relation, Site) {
	t.Helper()
	f := factsFor(t, facts, tsPath)
	for _, r := range f.Relations {
		if r.DstFQN == symGreet && len(f.Sites) == 1 {
			return r, f.Sites[0]
		}
	}
	t.Fatalf("no single reference to greet: relations %+v sites %+v", f.Relations, f.Sites)
	return Relation{}, Site{}
}

func TestUTF16ColumnsBecomeByteColumns(t *testing.T) {
	const utf16Enc = scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart
	b := strings.Index(tsWideLine, "greet(")
	at := int(u16(tsWideLine[:b]))
	base := Options{RepoRoot: "/build/repo", KnownPaths: []string{tsPath}, KeepSites: true}

	t.Run("converted from the stored text", func(t *testing.T) {
		opts := base
		opts.Text = func(p string) (string, bool) { return tsText(), p == tsPath }
		facts, st := ingestFixture(t, opts, tsDoc(utf16Enc))
		rel, site := greetRef(t, facts)
		if rel.Evidence.Range.Start.Col != b || rel.Evidence.Range.End.Col != b+5 {
			t.Errorf("evidence columns %+v, want bytes %d..%d", rel.Evidence.Range, b, b+5)
		}
		if site.Col != b || site.Len != 5 {
			t.Errorf("site at %d len %d, want %d len 5", site.Col, site.Len, b)
		}
		if st.ColumnsConverted != 1 || st.ColumnsUnconverted != 0 {
			t.Errorf("converted %d unconverted %d, want 1 and 0", st.ColumnsConverted, st.ColumnsUnconverted)
		}
		if s := symbolByFQN(t, factsFor(t, facts, tsPath), symTSRun); s.Range.Start.Col != 16 {
			t.Errorf("a definition on an ASCII line moved: %+v", s.Range)
		}
	})
	t.Run("left in UTF-16 units when no text is stored", func(t *testing.T) {
		opts := base
		opts.Text = func(string) (string, bool) { return "", false }
		facts, st := ingestFixture(t, opts, tsDoc(utf16Enc))
		if rel, _ := greetRef(t, facts); rel.Evidence.Range.Start.Col != at {
			t.Errorf("column %d, want the indexer's %d", rel.Evidence.Range.Start.Col, at)
		}
		if st.ColumnsUnconverted != 1 || st.ColumnsConverted != 0 {
			t.Errorf("converted %d unconverted %d, want 0 and 1", st.ColumnsConverted, st.ColumnsUnconverted)
		}
	})
	t.Run("a UTF-8 document never asks for text", func(t *testing.T) {
		opts := base
		opts.Text = func(p string) (string, bool) {
			t.Errorf("Text(%q) was asked for a UTF-8 document", p)
			return "", false
		}
		facts, st := ingestFixture(t, opts, tsDoc(scippb.PositionEncoding_UTF8CodeUnitOffsetFromLineStart))
		if rel, _ := greetRef(t, facts); rel.Evidence.Range.Start.Col != at {
			t.Errorf("a UTF-8 column changed: %d, want %d", rel.Evidence.Range.Start.Col, at)
		}
		if st.ColumnsConverted+st.ColumnsUnconverted != 0 {
			t.Errorf("a UTF-8 document was counted: %+v", st)
		}
	})
}
