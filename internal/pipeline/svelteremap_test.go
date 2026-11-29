package pipeline

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf16"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/satyendrakumarsingh/graphlume/internal/sourcemap"
)

func rng(l1, c1, l2, c2 int32) scippb.Range {
	return scippb.Range{Start: scippb.Position{Line: l1, Character: c1}, End: scippb.Position{Line: l2, Character: c2}}
}

// tinyShadow is a mirror "xab\nYcd\n" whose map places a, b, c and d on the
// component's "ab\ncd\n"; x and Y are text the generator made up.
func tinyShadow(t *testing.T, component, source string) *svelteShadow {
	t.Helper()
	m, err := sourcemap.Parse([]byte(`{"version":3,"sources":["A.svelte"],"names":[],"mappings":"CAAA,CAAC;CACD,CAAC"}`))
	if err != nil {
		t.Fatal(err)
	}
	return newSvelteShadow(component, []byte(source), []byte("xab\nYcd\n"), m)
}

func TestMapNameMovesOnlyCopiedText(t *testing.T) {
	s := tinyShadow(t, "src/A.svelte", "ab\ncd\n")
	if got, ok := s.mapName(rng(0, 1, 0, 3)); !ok || got != rng(0, 0, 0, 2) {
		t.Errorf("ab: %v, %v; want %v", got, ok, rng(0, 0, 0, 2))
	}
	if got, ok := s.mapName(rng(1, 1, 1, 3)); !ok || got != rng(1, 0, 1, 2) {
		t.Errorf("cd: %v, %v", got, ok)
	}
	for _, r := range []scippb.Range{rng(0, 0, 0, 1), rng(1, 0, 1, 2), rng(0, 1, 1, 1), rng(0, 2, 0, 2)} {
		if got, ok := s.mapName(r); ok {
			t.Errorf("%v mapped to %v: made-up, partly made-up, multi-line or empty text has no place in the component", r, got)
		}
	}
	// The map places d where the component has e: not the same text.
	if got, ok := tinyShadow(t, "src/A.svelte", "ab\nce\n").mapName(rng(1, 1, 1, 3)); ok {
		t.Errorf("cd mapped onto ce: %v", got)
	}
	// The component spells cd as the start of a longer name: not this name.
	if got, ok := tinyShadow(t, "src/A.svelte", "ab\ncdz\n").mapName(rng(1, 1, 1, 3)); ok {
		t.Errorf("cd mapped into cdz: %v", got)
	}
}

func TestMapSpanNeedsBothEnds(t *testing.T) {
	s := tinyShadow(t, "src/A.svelte", "ab\ncd\n")
	if got, ok := s.mapSpan(rng(0, 1, 1, 3)); !ok || got != rng(0, 0, 1, 2) {
		t.Errorf("span: %v, %v; want %v", got, ok, rng(0, 0, 1, 2))
	}
	for _, r := range []scippb.Range{rng(0, 0, 1, 3), rng(0, 1, 1, 0)} {
		if got, ok := s.mapSpan(r); ok {
			t.Errorf("%v mapped to %v", r, got)
		}
	}
}

func TestScriptOnlyMirrorKeepsItsPositions(t *testing.T) {
	s := newSvelteShadow("src/B.svelte", nil, nil, nil)
	if got, ok := s.mapName(rng(3, 4, 3, 5)); !ok || got != rng(3, 4, 3, 5) {
		t.Errorf("%v, %v", got, ok)
	}
}

func TestRewriteSvelteIndexNamesComponentsOnly(t *testing.T) {
	s := tinyShadow(t, "web/src/A.svelte", "ab\ncd\n")
	ss := &svelteShadows{byMirror: map[string]*svelteShadow{s.Mirror: s}}
	const mirrorSym = "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/ab."
	const madeUp = "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/x."
	def := &scippb.Occurrence{Symbol: mirrorSym, SymbolRoles: int32(scippb.SymbolRole_Definition)}
	def.SetSourceRange(rng(0, 1, 0, 3))
	def.SetEnclosingSourceRange(rng(0, 1, 1, 3))
	synthetic := &scippb.Occurrence{Symbol: madeUp, SymbolRoles: int32(scippb.SymbolRole_Definition)}
	synthetic.SetSourceRange(rng(0, 0, 0, 1))
	local := &scippb.Occurrence{Symbol: "local 0"}
	local.SetSourceRange(rng(1, 1, 1, 3))
	ref := &scippb.Occurrence{Symbol: mirrorSym}
	ref.SetSourceRange(rng(0, 0, 0, 2))
	idx := &scippb.Index{
		Metadata: &scippb.Metadata{ProjectRoot: "file:///repo/web", ToolInfo: &scippb.ToolInfo{Name: "scip-typescript", Version: "0.3.14"}},
		Documents: []*scippb.Document{
			{
				RelativePath: "src/A.svelte.ts", Language: "typescript", Text: "xab\nYcd\n",
				Occurrences: []*scippb.Occurrence{def, synthetic, local},
				Symbols: []*scippb.SymbolInformation{{
					Symbol:        mirrorSym,
					Relationships: []*scippb.Relationship{{Symbol: madeUp, IsReference: true}},
				}},
			},
			{RelativePath: "src/b.ts", Language: "typescript", Occurrences: []*scippb.Occurrence{ref}},
		},
		ExternalSymbols: []*scippb.SymbolInformation{{Symbol: "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/ext."}},
	}
	raw, err := proto.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "web.scip")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// A project the mirror is not in: nothing to do, the file is untouched.
	if st, err := rewriteSvelteIndex(context.Background(), p, "api", ss); err != nil || st != (remapStats{}) {
		t.Fatalf("other project: %+v, %v", st, err)
	}
	if same, _ := os.ReadFile(p); !bytes.Equal(same, raw) {
		t.Fatal("the index of a project with no mirror was rewritten")
	}

	st, err := rewriteSvelteIndex(context.Background(), p, "web", ss)
	if err != nil {
		t.Fatal(err)
	}
	if st.Kept != 2 || st.Dropped != 1 {
		t.Errorf("stats %+v, want 2 kept and the made-up one dropped", st)
	}
	out, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte(".svelte.ts")) {
		t.Fatal("the rewritten index still names the mirror")
	}
	var got scippb.Index
	if err := proto.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	doc := got.GetDocuments()[0]
	if doc.GetRelativePath() != "src/A.svelte" || doc.GetText() != "" || len(doc.GetOccurrences()) != 2 {
		t.Fatalf("component document %q, text %q, %d occurrences", doc.GetRelativePath(), doc.GetText(), len(doc.GetOccurrences()))
	}
	d := doc.GetOccurrences()[0]
	if r, _ := d.SourceRange(); r != rng(0, 0, 0, 2) {
		t.Errorf("definition at %v, want %v", r, rng(0, 0, 0, 2))
	}
	if r, ok := d.EnclosingSourceRange(); !ok || r != rng(0, 0, 1, 2) {
		t.Errorf("enclosing %v, %v; want %v", r, ok, rng(0, 0, 1, 2))
	}
	if !strings.Contains(d.GetSymbol(), "`A.svelte`/ab.") {
		t.Errorf("definition symbol %q", d.GetSymbol())
	}
	if l := doc.GetOccurrences()[1]; l.GetSymbol() != "local 0" {
		t.Errorf("local symbol renamed: %q", l.GetSymbol())
	} else if r, _ := l.SourceRange(); r != rng(1, 0, 1, 2) {
		t.Errorf("local at %v", r)
	}
	if rel := doc.GetSymbols()[0].GetRelationships()[0].GetSymbol(); !strings.Contains(rel, "`A.svelte`/x.") {
		t.Errorf("relationship %q", rel)
	}
	b := got.GetDocuments()[1].GetOccurrences()[0]
	if b.GetSymbol() != d.GetSymbol() {
		t.Errorf("the reference from b.ts names %q, the definition %q", b.GetSymbol(), d.GetSymbol())
	}
	if r, _ := b.SourceRange(); r != rng(0, 0, 0, 2) {
		t.Errorf("a .ts document's positions moved: %v", r)
	}
	if es := got.GetExternalSymbols()[0].GetSymbol(); !strings.Contains(es, "`A.svelte`/ext.") {
		t.Errorf("external symbol %q", es)
	}
}

// An enclosing range whose ends do not both map is dropped, in the typed and
// in the deprecated encoding alike, rather than kept at mirror positions.
func TestRewriteDropsAnEnclosingRangeThatDoesNotMap(t *testing.T) {
	s := tinyShadow(t, "src/A.svelte", "ab\ncd\n")
	r := &shadowRenamer{mirrors: map[string]*svelteShadow{}, cache: map[string]string{}}
	typed := &scippb.Occurrence{Symbol: "local 0"}
	typed.SetSourceRange(rng(0, 1, 0, 3))
	typed.SetEnclosingSourceRange(rng(0, 0, 1, 3))
	legacy := &scippb.Occurrence{Symbol: "local 1"}
	legacy.SetSourceRange(rng(1, 1, 1, 3))
	// Field 7, enclosing_range, packed: 0, 0, 1, 3.
	var packed []byte
	for _, v := range []uint64{0, 0, 1, 3} {
		packed = protowire.AppendVarint(packed, v)
	}
	raw := protowire.AppendBytes(protowire.AppendTag(nil, 7, protowire.BytesType), packed)
	if err := (proto.UnmarshalOptions{Merge: true}).Unmarshal(raw, legacy); err != nil {
		t.Fatal(err)
	}
	if _, ok := legacy.EnclosingSourceRange(); !ok {
		t.Fatal("the fixture has no deprecated enclosing range")
	}
	d := &scippb.Document{RelativePath: "src/A.svelte.ts", Occurrences: []*scippb.Occurrence{typed, legacy}}
	var st remapStats
	s.rewrite(d, "src/A.svelte", r, &st)
	if st.Kept != 2 {
		t.Fatalf("stats %+v", st)
	}
	for _, occ := range d.GetOccurrences() {
		if enc, ok := occ.EnclosingSourceRange(); ok {
			t.Errorf("%s keeps the enclosing range %v, which starts on made-up text", occ.GetSymbol(), enc)
		}
	}
}

// loadCounter reads testdata/svelte: Counter.svelte, written by hand, and
// what svelte2tsx 0.7.63 (with svelte 5.57.3 and typescript 5.9.3, the
// peers it is pinned with) made of it through svelte2tsx.cjs. To
// regenerate, follow Task 6 of docs/plans/2026-11-29-plan-E-coverage-gaps.md:
// npm pack svelte2tsx@0.7.63 and its pinned peers, check each sha256
// against the pin, install them together with --prefix into a scratch
// directory and --legacy-peer-deps, and run
// node svelte2tsx.cjs <prefix>/lib/node_modules/svelte2tsx <work>.
func loadCounter(t *testing.T) (src, gen []byte, m *sourcemap.Map) {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", "svelte", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	src, gen = read("Counter.svelte"), read("Counter.svelte.ts.golden")
	m, err := sourcemap.Parse(read("Counter.svelte.ts.map.json"))
	if err != nil {
		t.Fatal(err)
	}
	return src, gen, m
}

// counterLabels are where Counter.svelte spells each name, 0-based lines.
// Lines 11 and 12 are markup.
var counterLabels = map[string][]int32{
	"formatCount": {1, 12},
	"start":       {3, 4},
	"count":       {4, 7, 12},
	"increment":   {6, 11},
}

type token struct {
	text     string
	line     int32
	from, to int32
}

var identRE = regexp.MustCompile(`[A-Za-z_$][A-Za-z0-9_$]*`)

// identTokens are the names in text, with UTF-16 columns, the unit
// scip-typescript and the map count in. svelte2tsx's output is not all
// ASCII (its /*Ωignore_startΩ*/ markers), so a byte column is not one;
// the names themselves are ASCII.
func identTokens(text []byte) []token {
	var out []token
	for i, line := range strings.Split(string(text), "\n") {
		for _, m := range identRE.FindAllStringIndex(line, -1) {
			from := int32(len(utf16.Encode([]rune(line[:m[0]]))))
			out = append(out, token{text: line[m[0]:m[1]], line: int32(i), from: from, to: from + int32(m[1]-m[0])})
		}
	}
	return out
}

// TestSvelte2TSXOutputMapsBackToTheLabelledLines treats every name in the
// real svelte2tsx output as if scip-typescript had reported it: each one
// that maps must land where the component spells exactly that name, a name
// the component never spells must never map, and every labelled name,
// markup included, must be reached.
func TestSvelte2TSXOutputMapsBackToTheLabelledLines(t *testing.T) {
	src, gen, m := loadCounter(t)
	for _, b := range src {
		if b >= 0x80 {
			t.Fatal("Counter.svelte is not ASCII, so a UTF-16 column is not a byte column into it")
		}
	}
	s := newSvelteShadow("src/Counter.svelte", src, gen, m)
	srcLines := strings.Split(string(src), "\n")
	hit := map[string]map[int32]bool{}
	madeUp := 0
	for _, tok := range identTokens(gen) {
		spelled := regexp.MustCompile(`(^|[^A-Za-z0-9_$])` + regexp.QuoteMeta(tok.text) + `([^A-Za-z0-9_$]|$)`).Match(src)
		if !spelled {
			madeUp++
		}
		got, ok := s.mapName(rng(tok.line, tok.from, tok.line, tok.to))
		if !ok {
			continue
		}
		if !spelled {
			t.Errorf("%q, which the component never spells, mapped to %v", tok.text, got)
			continue
		}
		l := srcLines[got.Start.Line]
		if int(got.End.Character) > len(l) || l[got.Start.Character:got.End.Character] != tok.text {
			t.Errorf("%q mapped to line %d columns %d-%d, where the component has %q",
				tok.text, got.Start.Line, got.Start.Character, got.End.Character, l)
			continue
		}
		if hit[tok.text] == nil {
			hit[tok.text] = map[int32]bool{}
		}
		hit[tok.text][got.Start.Line] = true
	}
	if madeUp == 0 {
		t.Fatal("svelte2tsx's output has no name of its own; the fixture no longer shows that its names are dropped")
	}
	for name, lines := range counterLabels {
		for _, l := range lines {
			if !hit[name][l] {
				t.Errorf("%s on component line %d is reached by no mapped name", name, l)
			}
		}
	}
}

// writeIndex marshals idx to a .scip file in a temporary directory.
func writeIndex(t *testing.T, idx *scippb.Index) string {
	t.Helper()
	raw, err := proto.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "web.scip")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// scip-typescript documents each file's module symbol with the file's name
// (module "A.svelte.ts"), and the graph keeps a symbol's documentation and
// signature as its doc and signature: no text that names a mirror may stay.
// A file of the user's own that happens to share a mirror's name keeps it.
func TestRewriteSvelteIndexRenamesMirrorsInDocumentation(t *testing.T) {
	s := tinyShadow(t, "web/src/A.svelte", "ab\ncd\n")
	ss := &svelteShadows{byMirror: map[string]*svelteShadow{s.Mirror: s}}
	const module = "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/"
	idx := &scippb.Index{
		Metadata: &scippb.Metadata{ProjectRoot: "file:///repo/web", ToolInfo: &scippb.ToolInfo{Name: "scip-typescript", Version: "0.3.14"}},
		Documents: []*scippb.Document{
			{
				RelativePath: "src/A.svelte.ts", Language: "typescript",
				Symbols: []*scippb.SymbolInformation{{
					Symbol:        module,
					Documentation: []string{"```ts\nmodule \"A.svelte.ts\"\n```"},
					SignatureDocumentation: &scippb.Signature{
						Language:    "typescript",
						Text:        "function ab(): void // declared in src/A.svelte.ts",
						Occurrences: []*scippb.Occurrence{{Symbol: "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/ab()."}},
					},
				}},
			},
			{
				RelativePath: "src/b.ts", Language: "typescript",
				Symbols: []*scippb.SymbolInformation{{
					Symbol:                 "scip-typescript npm web 1.0.0 src/`b.ts`/f().",
					Documentation:          []string{"calls ab from web/src/A.svelte.ts"},
					SignatureDocumentation: &scippb.Signature{Text: "const f: typeof import(\"A.svelte.ts\")"},
				}},
			},
			{
				// The user's own rune module, named like the mirror.
				RelativePath: "lib/A.svelte.ts", Language: "typescript",
				Symbols: []*scippb.SymbolInformation{{
					Symbol:        "scip-typescript npm web 1.0.0 lib/`A.svelte.ts`/",
					Documentation: []string{"```ts\nmodule \"A.svelte.ts\"\n```"},
				}},
			},
		},
		ExternalSymbols: []*scippb.SymbolInformation{{
			Symbol:                 "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/ext.",
			Documentation:          []string{"from src/A.svelte.ts"},
			SignatureDocumentation: &scippb.Signature{Text: "let ext: A.svelte.ts"},
		}},
	}
	p := writeIndex(t, idx)
	if _, err := rewriteSvelteIndex(context.Background(), p, "web", ss); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var got scippb.Index
	if err := proto.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	mod := got.GetDocuments()[0].GetSymbols()[0]
	if d := mod.GetDocumentation()[0]; d != "```ts\nmodule \"A.svelte\"\n```" {
		t.Errorf("module documentation %q", d)
	}
	if sd := mod.GetSignatureDocumentation(); sd.GetText() != "function ab(): void // declared in src/A.svelte" ||
		sd.GetOccurrences()[0].GetSymbol() != "scip-typescript npm web 1.0.0 src/`A.svelte`/ab()." {
		t.Errorf("signature documentation %q, its occurrence %q", sd.GetText(), sd.GetOccurrences()[0].GetSymbol())
	}
	b := got.GetDocuments()[1].GetSymbols()[0]
	if d := b.GetDocumentation()[0]; d != "calls ab from web/src/A.svelte" {
		t.Errorf("documentation in another file %q", d)
	}
	if sd := b.GetSignatureDocumentation().GetText(); sd != "const f: typeof import(\"A.svelte\")" {
		t.Errorf("signature in another file %q", sd)
	}
	if d := got.GetDocuments()[2].GetSymbols()[0].GetDocumentation()[0]; d != "```ts\nmodule \"A.svelte.ts\"\n```" {
		t.Errorf("the user's own lib/A.svelte.ts lost its name: %q", d)
	}
	ext := got.GetExternalSymbols()[0]
	if d, sd := ext.GetDocumentation()[0], ext.GetSignatureDocumentation().GetText(); d != "from src/A.svelte" || sd != "let ext: A.svelte" {
		t.Errorf("external symbol documentation %q, signature %q", d, sd)
	}
	// Apart from the user's own file, nothing names the mirror.
	got.Documents = got.Documents[:2]
	rest, err := proto.Marshal(&got)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rest, []byte(".svelte.ts")) {
		t.Errorf("the rewritten index still names the mirror: %q", rest)
	}
}

// lineBreakShadow is a component whose text, copied unchanged into its
// mirror, starts with a string literal holding brk, then the lines foo and
// bar; the map (split on "\n", as source maps are) places each line on
// itself. TypeScript also ends a line at brk, so scip-typescript reports
// foo on line 2 and bar on line 3, where the map's line 2 is bar.
func lineBreakShadow(t *testing.T, brk string) *svelteShadow {
	t.Helper()
	m, err := sourcemap.Parse([]byte(`{"version":3,"sources":["L.svelte"],"names":[],"mappings":"AAAA;AACA,CAAC,CAAC;AACF,CAAC,CAAC"}`))
	if err != nil {
		t.Fatal(err)
	}
	text := []byte("\"" + brk + "\"\nfoo\nbar\n")
	return newSvelteShadow("src/L.svelte", text, text, m)
}

// A lone "\r", U+2028 and U+2029 end a line for TypeScript but not for a
// source map or for GraphLume, so a component or mirror holding one cannot
// be mapped: every occurrence in it is dropped, never moved onto other text.
func TestMirrorWithAnotherLineBreakIsNotMapped(t *testing.T) {
	for name, brk := range map[string]string{"lone CR": "\r", "U+2028": "\u2028", "U+2029": "\u2029"} {
		t.Run(name, func(t *testing.T) {
			s := lineBreakShadow(t, brk)
			for _, r := range []scippb.Range{rng(2, 0, 2, 3), rng(3, 0, 3, 3), rng(1, 0, 1, 3)} {
				if got, ok := s.mapName(r); ok {
					t.Errorf("%v mapped to %v", r, got)
				}
				if got, ok := s.mapSpan(r); ok {
					t.Errorf("span %v mapped to %v", r, got)
				}
			}
			foo := &scippb.Occurrence{Symbol: "local 0"}
			foo.SetSourceRange(rng(2, 0, 2, 3))
			d := &scippb.Document{RelativePath: "src/L.svelte.ts", Occurrences: []*scippb.Occurrence{foo}}
			var st remapStats
			s.rewrite(d, "src/L.svelte", &shadowRenamer{mirrors: map[string]*svelteShadow{}, cache: map[string]string{}}, &st)
			if st.Kept != 0 || st.Dropped != 1 || len(d.GetOccurrences()) != 0 {
				t.Errorf("stats %+v, %d occurrences left: want foo dropped", st, len(d.GetOccurrences()))
			}
		})
	}
	// Only the component holding one: still not mapped.
	m, err := sourcemap.Parse([]byte(`{"version":3,"sources":["A.svelte"],"names":[],"mappings":"CAAA,CAAC;CACD,CAAC"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := newSvelteShadow("src/A.svelte", []byte("ab\ncd\"\r\"\n"), []byte("xab\nYcd\n"), m).mapName(rng(0, 1, 0, 3)); ok {
		t.Errorf("a component with a lone CR mapped: %v", got)
	}
	// A <script>-only mirror keeps the component's positions, which a lone
	// CR shifts the same way: dropped too.
	if got, ok := newSvelteShadow("src/B.svelte", []byte("<script>\n\"\r\";\nlet a;\n</script>\n"), nil, nil).mapName(rng(2, 4, 2, 5)); ok {
		t.Errorf("a <script>-only mirror with a lone CR kept %v", got)
	}
}

// "\r\n" is one line break for TypeScript as for the map; the "\r" a split
// on "\n" leaves at the end of a line is never part of a name.
func TestCRLFComponentStillMaps(t *testing.T) {
	m, err := sourcemap.Parse([]byte(`{"version":3,"sources":["A.svelte"],"names":[],"mappings":"CAAA,CAAC;CACD,CAAC"}`))
	if err != nil {
		t.Fatal(err)
	}
	s := newSvelteShadow("src/A.svelte", []byte("ab\r\ncd\r\n"), []byte("xab\r\nYcd\r\n"), m)
	if got, ok := s.mapName(rng(0, 1, 0, 3)); !ok || got != rng(0, 0, 0, 2) {
		t.Errorf("ab: %v, %v; want %v", got, ok, rng(0, 0, 0, 2))
	}
	if got, ok := s.mapName(rng(1, 1, 1, 3)); !ok || got != rng(1, 0, 1, 2) {
		t.Errorf("cd: %v, %v; want %v", got, ok, rng(1, 0, 1, 2))
	}
	if got, ok := s.mapSpan(rng(0, 1, 1, 3)); !ok || got != rng(0, 0, 1, 2) {
		t.Errorf("span: %v, %v; want %v", got, ok, rng(0, 0, 1, 2))
	}
	// A range running onto the "\r" is not a name the component spells.
	if got, ok := s.mapName(rng(0, 1, 0, 4)); ok {
		t.Errorf("ab plus the CR mapped to %v", got)
	}
}

// A documentation text names a mirror only where a whole name ends in it:
// a rune module whose name ends like a component's mirror, a file of
// another directory with the same relative path, and a .svelte.tsx file
// are not the mirror, and keep their names.
func TestRenamerTextRenamesWholeMirrorNamesOnly(t *testing.T) {
	s := newSvelteShadow("web/src/Counter.svelte", nil, nil, nil)
	ss := &svelteShadows{byMirror: map[string]*svelteShadow{s.Mirror: s}, dirs: []string{"web"}}
	r := &shadowRenamer{mirrors: ss.renamable("web"), cache: map[string]string{}}
	for in, want := range map[string]string{
		"```ts\nmodule \"Counter.svelte.ts\"\n```":                      "```ts\nmodule \"Counter.svelte\"\n```",
		"```ts\nmodule \"useCounter.svelte.ts\"\n```":                   "```ts\nmodule \"useCounter.svelte.ts\"\n```",
		"import(\"Counter.svelte.tsx\")":                                "import(\"Counter.svelte.tsx\")",
		"see other/src/Counter.svelte.ts":                               "see other/src/Counter.svelte.ts",
		"see src/Counter.svelte.ts and web/src/Counter.svelte.ts":       "see src/Counter.svelte and web/src/Counter.svelte",
		"at /home/me/repo/web/src/Counter.svelte.ts:3":                  "at /home/me/repo/web/src/Counter.svelte:3",
		"<Counter.svelte.ts>, `Counter.svelte.ts`, (Counter.svelte.ts)": "<Counter.svelte>, `Counter.svelte`, (Counter.svelte)",
		"Counter.svelte.ts":                                             "Counter.svelte",
	} {
		if got := r.text(in, ""); got != want {
			t.Errorf("text(%q) = %q, want %q", in, got, want)
		}
	}
	// The user's own Counter.svelte.ts elsewhere documents its own name.
	if got := r.text("module \"Counter.svelte.ts\"", "Counter.svelte.ts"); got != "module \"Counter.svelte.ts\"" {
		t.Errorf("the user's own file renamed: %q", got)
	}
}

// Project api's index may name a symbol of a component mirrored in project
// web: that symbol is renamed too, though api has no mirror of its own.
func TestRewriteSvelteIndexRenamesAnotherProjectsMirror(t *testing.T) {
	s := tinyShadow(t, "web/src/A.svelte", "ab\ncd\n")
	ss := &svelteShadows{byMirror: map[string]*svelteShadow{s.Mirror: s}, dirs: []string{"web", "api"}}
	ref := &scippb.Occurrence{Symbol: "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/ab."}
	ref.SetSourceRange(rng(0, 0, 0, 2))
	p := writeIndex(t, &scippb.Index{
		Metadata: &scippb.Metadata{ProjectRoot: "file:///repo/api", ToolInfo: &scippb.ToolInfo{Name: "scip-typescript", Version: "0.3.14"}},
		Documents: []*scippb.Document{{
			RelativePath: "src/use.ts", Language: "typescript", Occurrences: []*scippb.Occurrence{ref},
			Symbols: []*scippb.SymbolInformation{{
				Symbol:        "scip-typescript npm api 1.0.0 src/`use.ts`/f().",
				Documentation: []string{"calls ab from ../web/src/A.svelte.ts"},
			}},
		}},
	})
	st, err := rewriteSvelteIndex(context.Background(), p, "api", ss)
	if err != nil {
		t.Fatal(err)
	}
	if st != (remapStats{}) {
		t.Errorf("stats %+v for a project with no mirror document", st)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(".svelte.ts")) {
		t.Errorf("api's index still names web's mirror: %q", raw)
	}
}

// The notes count what each kind of mirror lost.
func TestSvelteNoteCountsDropsByKind(t *testing.T) {
	conv := newSvelteShadow("src/A.svelte", nil, nil, &sourcemap.Map{})
	plain := newSvelteShadow("src/B.svelte", nil, nil, nil)
	notes := strings.Join(svelteNote(map[string]*svelteShadow{"a": conv, "b": plain}, remapStats{Kept: 3, Dropped: 5, ConvertedDropped: 2}), "\n")
	for _, want := range []string{
		"1 Svelte component read whole through svelte2tsx, markup included; 2 compiler occurrences that did not map back to a component line left out",
		"1 Svelte component read as its <script> blocks only; 3 compiler occurrences that could not be placed in it left out",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes %q, want %q", notes, want)
		}
	}
}
