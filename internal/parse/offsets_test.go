package parse

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Audit 6.1 check 7: a non-ASCII comment before the symbols, CRLF line endings
// and a byte order mark must not change what a file's definitions and
// references are called or where they are.
//
// The index stores a 1-based line and a 0-based BYTE column (model.Position).
// The check therefore compares, for every definition and reference, its name
// and the bytes its stored range covers in the file as written. A parser that
// counted characters where it should count bytes, or that let a CR or the
// mark leak into a column, covers different bytes in the variant than in the
// plain file, or a different name.
//
// Every Typed and Resolved language is checked, on the files of its
// conformance fixture (fixtures/langs/<language>).

// lineComment is a comment line, in each language, that may stand above the
// first line of a file without changing what the file declares.
var lineComment = map[string]string{
	"c_sharp": "// %s", "cpp": "// %s", "go": "// %s", "java": "// %s",
	"javascript": "// %s", "kotlin": "// %s", "rust": "// %s", "scala": "// %s",
	"tsx": "// %s", "typescript": "// %s", "apex": "// %s", "c": "// %s",
	"cuda": "// %s", "d": "// %s", "dart": "// %s", "fsharp": "// %s",
	"glsl": "// %s", "groovy": "// %s", "hlsl": "// %s", "objc": "// %s",
	"proto": "// %s", "rescript": "// %s", "solidity": "// %s", "swift": "// %s",
	"zig":    "// %s",
	"python": "# %s", "ruby": "# %s", "bash": "# %s", "crystal": "# %s",
	"elixir": "# %s", "julia": "# %s", "nim": "# %s", "perl": "# %s",
	"powershell": "# %s", "r": "# %s", "cmake": "# %s", "graphql": "# %s",
	"hcl": "# %s", "gdscript": "# %s",
	"clojure": "; %s", "erlang": "%% %s", "matlab": "%% %s",
	"haskell": "-- %s", "lua": "-- %s", "fortran": "! %s",
	"ocaml":  "(* %s *)",
	"svelte": "<!-- %s -->", "vue": "<!-- %s -->",
	// PHP: text before the opening tag is inline HTML, which declares nothing.
	"php": "%s",
	// Astro: the component script must open the file, so the comment goes in
	// the template at the end instead (see commentFirst).
	"astro": "<!-- %s -->",
}

// commentLast lists the languages whose comment is appended rather than put
// first, because something must open the file.
var commentLast = map[string]bool{"astro": true}

const nonASCII = "Grüße — 日本語 ✓ ünïcödé"

// spanFact is one definition or reference as the index would store it: its
// name, kind and the bytes its range covers, with any CR dropped.
type spanFact struct {
	what, name, kind string
	line             int // the start line in the plain file, to order and report
	text             string
}

func (f spanFact) key() string {
	return fmt.Sprintf("%s %s %s %q", f.what, f.kind, f.name, f.text)
}

// byteOffset is the offset in src of a stored (line, byte column).
func byteOffset(src []byte, p model.Position) (int, bool) {
	off := 0
	for line := 1; line < p.Line; line++ {
		i := bytes.IndexByte(src[off:], '\n')
		if i < 0 {
			return 0, false
		}
		off += i + 1
	}
	off += p.Col
	if off > len(src) {
		return 0, false
	}
	return off, true
}

const wholeFileText = "<the whole file>"

func spanText(src []byte, r model.Range) (string, bool) {
	a, okA := byteOffset(src, r.Start)
	b, okB := byteOffset(src, r.End)
	if !okA || !okB || b < a {
		return "", false
	}
	return strings.ReplaceAll(string(src[a:b]), "\r", ""), true
}

func spanFacts(t *testing.T, label string, src []byte, res *Result, lineShift int, sfc bool) []spanFact {
	t.Helper()
	var out []spanFact
	for _, s := range res.Symbols {
		// A single-file component is one definition that opens at the top of
		// the file and runs to its last line (componentSymbol), so a line put
		// above the first one, or a mark before it, is rightly inside it. It
		// is compared as "the whole file".
		if sfc && s.Range.Start == (model.Position{Line: 1}) {
			out = append(out, spanFact{what: "def", name: s.Name, kind: string(s.Kind), text: wholeFileText})
			continue
		}
		text, ok := spanText(src, s.Range)
		if !ok {
			t.Errorf("%s: definition %s has a range outside the file: %+v", label, s.Name, s.Range)
			continue
		}
		out = append(out, spanFact{what: "def", name: s.Name, kind: string(s.Kind), line: s.Range.Start.Line - lineShift, text: text})
	}
	for _, r := range res.References {
		text, ok := spanText(src, r.Range)
		if !ok {
			t.Errorf("%s: reference %s has a range outside the file: %+v", label, r.Name, r.Range)
			continue
		}
		out = append(out, spanFact{what: "ref", name: r.Name, kind: r.Kind, line: r.Range.Start.Line - lineShift, text: text})
	}
	return out
}

type offsetVariant struct {
	name      string
	lineShift int // lines the variant adds above the plain file's first line
	make      func(lang string, src []byte) []byte
}

func withComment(lang string, src []byte) []byte {
	c := []byte(fmt.Sprintf(lineComment[lang], nonASCII) + "\n")
	if commentLast[lang] {
		if len(src) > 0 && src[len(src)-1] != '\n' {
			src = append(append([]byte{}, src...), '\n')
		}
		return append(append([]byte{}, src...), c...)
	}
	return append(c, src...)
}

func withCRLF(_ string, src []byte) []byte {
	return bytes.ReplaceAll(src, []byte("\n"), []byte("\r\n"))
}

func withBOM(_ string, src []byte) []byte {
	return append([]byte("\xEF\xBB\xBF"), src...)
}

func commentShift(lang string) int {
	if commentLast[lang] {
		return 0
	}
	return 1
}

func TestOffsetsSurviveNonASCIICRLFAndBOM(t *testing.T) {
	langs := append(LanguagesInTier(TierTyped), LanguagesInTier(TierResolved)...)
	sort.Strings(langs)
	reg := NewRegistry()
	for _, lang := range langs {
		t.Run(lang, func(t *testing.T) {
			if _, ok := lineComment[lang]; !ok {
				t.Fatalf("%s is Typed or Resolved and has no comment syntax in this test: add one", lang)
			}
			dir := filepath.Join(langFixtureRoot, lang)
			files := fixtureSources(t, dir)
			if len(files) == 0 {
				t.Fatalf("%s is Typed or Resolved and has no conformance fixture in %s", lang, dir)
			}
			p := reg.ForLanguage(lang)
			if p == nil {
				t.Fatalf("no parser for %s", lang)
			}
			variants := []offsetVariant{
				{"non-ASCII comment", commentShift(lang), withComment},
				{"CRLF", 0, withCRLF},
				{"BOM", 0, withBOM},
				{"BOM+CRLF+non-ASCII comment", commentShift(lang), func(l string, s []byte) []byte {
					return withBOM(l, withCRLF(l, withComment(l, s)))
				}},
			}
			facts := 0
			for _, rel := range files {
				plainSrc, err := os.ReadFile(filepath.Join(dir, rel)) //nolint:gosec // test fixture path
				if err != nil {
					t.Fatal(err)
				}
				plainSrc = bytes.ReplaceAll(plainSrc, []byte("\r\n"), []byte("\n"))
				plain, err := p.Parse(context.Background(), rel, plainSrc)
				if err != nil {
					t.Fatalf("%s: %v", rel, err)
				}
				want := spanFacts(t, rel, plainSrc, plain, 0, isSFC(lang))
				facts += len(want)
				for _, v := range variants {
					src := v.make(lang, plainSrc)
					res, err := p.Parse(context.Background(), rel, src)
					if err != nil {
						t.Fatalf("%s (%s): %v", rel, v.name, err)
					}
					got := spanFacts(t, rel+" ("+v.name+")", src, res, v.lineShift, isSFC(lang))
					compareSpanFacts(t, rel+" ("+v.name+")", want, got)
				}
			}
			if facts == 0 {
				t.Errorf("%s: the fixture yields no definition or reference, so nothing was checked", lang)
			}
		})
	}
}

// fixtureSources lists the files of a conformance fixture the conformance test
// parses: everything but expected.tsv and Markdown.
func fixtureSources(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return filepath.SkipDir
			}
			return err
		}
		if e.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == "expected.tsv" || strings.HasSuffix(rel, ".md") {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func compareSpanFacts(t *testing.T, label string, want, got []spanFact) {
	t.Helper()
	count := func(fs []spanFact) map[string]int {
		m := map[string]int{}
		for _, f := range fs {
			m[fmt.Sprintf("%d %s", f.line, f.key())]++
		}
		return m
	}
	w, g := count(want), count(got)
	var diffs []string
	for k, n := range w {
		if g[k] != n {
			diffs = append(diffs, fmt.Sprintf("  plain %dx, variant %dx: %s", n, g[k], k))
		}
	}
	for k, n := range g {
		if _, ok := w[k]; !ok {
			diffs = append(diffs, fmt.Sprintf("  plain 0x, variant %dx: %s", n, k))
		}
	}
	if len(diffs) > 0 {
		sort.Strings(diffs)
		if len(diffs) > 12 {
			diffs = append(diffs[:12], fmt.Sprintf("  ... and %d more", len(diffs)-12))
		}
		t.Errorf("%s: names or spans changed:\n%s", label, strings.Join(diffs, "\n"))
	}
}
