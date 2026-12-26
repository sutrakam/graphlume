package parse

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// Fuzz targets for the text scanners that run before or beside a parse: the
// conditional-compilation mask (cond.go), the macro scanner (cmacro.go and
// cmacro_c.go), the per-language span masks and source normalisers, the
// line-shape fallback (fallback.go) and the SFC splitter (sfc.go). Each
// rewrites or reads source text by offset, so each must stay within the text
// and keep every offset and line where it was.

// sameLines reports how out differs from src in a way that would move an
// offset or a line: a different length, or a line feed added or removed.
func sameLines(src, out []byte) error {
	if len(out) != len(src) {
		return fmt.Errorf("length %d, source %d", len(out), len(src))
	}
	for i := range src {
		if (src[i] == '\n') != (out[i] == '\n') {
			return fmt.Errorf("line feed changed at %d: %q -> %q", i, src[i], out[i])
		}
	}
	return nil
}

var condSeeds = []string{
	"#if A\nint a;\n#else\nint b;\n#endif\n",
	"#ifdef __cplusplus\nextern \"C\" {\n#endif\nint f(void);\n#ifdef __cplusplus\n}\n#endif\n",
	"Foo::Foo() : a_(1),\n#if HAVE_B\n    b_(2),\n#endif\n    c_(3) {}\n",
	"ILogger ForContext(ILogEventEnricher e)\n#if FEATURE\n    => new X().ForContext(e)\n#endif\n    ;\n",
	"#if 0\nx\n#elif 1\ny\n#else\nz\n#endif\n",
	"#region R\n#if false\nclass A {}\n#endif\n#endregion\n",
	"\xef\xbb\xbf#if A /* c\n */\nint a;\n#endif\n",
	"// note \\\r\n#if A\n#endif\n",
	"const char *s = \"a\\\r\n#if A\";\n#endif\n",
	"#if A\n#if B\n#else\n#else\n#endif\n#endif\n#endif\n#else\n",
	"#if A\rint a;\r#endif\r",
	"#define X 1 // note \\\n#if A\n#endif\n",
	"@\"#if A\" #if B\n#endif\n",
	"#if (A && \\\n B)\nint x = (\n#else\nint x = [\n#endif\n1);\n",
}

// FuzzCondMask drives the conditional-directive scanner, the grouping, the
// plan and its application. The directives are in order, inside the text and
// start at `#`; the groups' spans nest inside the text; and the masked text
// has the source's length and line feeds and differs from it only by spaces,
// only in the blanked branches and the selected groups' directive lines.
func FuzzCondMask(f *testing.F) {
	for i, s := range condSeeds {
		f.Add([]byte(s), i%2 == 0, uint16(0), uint16(len(s)))
		f.Add([]byte(s), true, uint16(len(s)/2), uint16(len(s)/2))
	}
	f.Fuzz(func(t *testing.T, src []byte, csharp bool, ea, eb uint16) {
		if len(src) > 1<<16 {
			t.Skip()
		}
		dirs := scanCondDirectives(src, csharp)
		prevEnd := 0
		for i, d := range dirs {
			if d.start < prevEnd || d.end < d.start || d.end > len(src) {
				t.Fatalf("directive %d spans [%d,%d) after %d in %d bytes", i, d.start, d.end, prevEnd, len(src))
			}
			if src[d.start] != '#' {
				t.Fatalf("directive %d starts at %q, not '#'", i, src[d.start])
			}
			prevEnd = d.end
		}
		groups := buildCondGroups(dirs)
		total := 0
		for i, g := range groups {
			if g.start < 0 || g.end < g.start || g.end > len(src) {
				t.Fatalf("group %d spans [%d,%d) in %d bytes", i, g.start, g.end, len(src))
			}
			if g.parent >= i || g.parent < -1 {
				t.Fatalf("group %d has parent %d", i, g.parent)
			}
			if len(g.branches) == 0 || g.keep < -1 || g.keep >= len(g.branches) {
				t.Fatalf("group %d has %d branches, keeps %d", i, len(g.branches), g.keep)
			}
			for bi, b := range g.branches {
				if b.bodyStart < g.start || b.bodyEnd < b.bodyStart || b.bodyEnd > g.end {
					t.Fatalf("group %d branch %d body [%d,%d) outside the group [%d,%d)", i, bi, b.bodyStart, b.bodyEnd, g.start, g.end)
				}
			}
			total += len(g.branches)
		}

		a, b := int(ea), int(eb)
		if a > b {
			a, b = b, a
		}
		for _, errs := range [][]condSpan{
			{{min(a, len(src)), min(b, len(src))}},
			{{0, len(src)}},
			nil,
		} {
			plan := planCondMask(src, append([]condGroup(nil), groups...), errs)
			if plan.branches < 0 || plan.branches > total {
				t.Fatalf("%d branches blanked of %d", plan.branches, total)
			}
			allowed := make([]bool, len(src))
			mark := func(s, e int) {
				if s < 0 || e > len(src) || e < s {
					t.Fatalf("span [%d,%d) outside %d bytes", s, e, len(src))
				}
				for i := s; i < e; i++ {
					allowed[i] = true
				}
			}
			for _, s := range plan.blanked {
				mark(s.start, s.end)
			}
			for i, g := range plan.groups {
				if !plan.selected[i] {
					continue
				}
				for _, br := range g.branches {
					mark(br.dir.start, br.dir.end)
				}
				mark(g.endif.start, g.endif.end)
			}
			out := plan.apply(src)
			if err := sameLines(src, out); err != nil {
				t.Fatalf("mask moved text: %v", err)
			}
			for i := range src {
				if out[i] == src[i] {
					continue
				}
				if out[i] != ' ' || !allowed[i] {
					t.Fatalf("byte %d changed %q -> %q outside what the plan blanks", i, src[i], out[i])
				}
			}
		}
	})
}

var macroSeeds = []string{
	"class EXPORT Foo { };\n",
	"static inline LIBAPI int f(void) { return 0; }\n",
	"struct DLL_PUBLIC Bar : public Base {};\n",
	"int f(int a) OVERRIDE;\nvoid g() NOEXCEPT {}\n",
	"PG_FUNCTION_INFO_V1(foo);\nDatum foo(PG_FUNCTION_ARGS) { }\n",
	"#define A(x) x\nA(int) y;\n",
	"@interface NS_SWIFT_NAME(Foo) Foo : NSObject\n@end\n",
	"/* c */ // d\n\"s\\\"\" 'c' R\"x(raw)x\" u8\"s\"\n",
	"\xef\xbb\xbf#if A \\\r\n B\nint x;\n#endif\n",
	"__attribute__((unused)) static int x;\nEXPORT_SYMBOL(x);\n",
	"TEST(Suite, Name) {\n  EXPECT_EQ(1, 1);\n}\n",
}

// FuzzMacroScan drives the C-family tokeniser, the macro candidate scan for
// C, C++ and Objective-C, and the mask they make. Tokens and candidates are in
// order, without overlap and inside the text; a rewrite is exactly as long as
// its span; and the masked text keeps the source's length and line feeds.
func FuzzMacroScan(f *testing.F) {
	for _, s := range macroSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		if len(src) > 1<<16 {
			t.Skip()
		}
		prev := 0
		for i, tk := range scanCTokens(src) {
			if tk.start < prev || tk.end <= tk.start || tk.end > len(src) {
				t.Fatalf("token %d spans [%d,%d) after %d in %d bytes", i, tk.start, tk.end, prev, len(src))
			}
			prev = tk.end
		}
		for _, lang := range []string{"c", "cpp", "objc"} {
			cands := findMacroCandidates(src, lang)
			prev := 0
			for i, c := range cands {
				if c.start < prev || c.end <= c.start || c.end > len(src) {
					t.Fatalf("%s: candidate %d %q spans [%d,%d) after %d in %d bytes", lang, i, c.name, c.start, c.end, prev, len(src))
				}
				if c.repl != nil && len(c.repl) != c.end-c.start {
					t.Fatalf("%s: candidate %d rewrite of %d bytes for a span of %d", lang, i, len(c.repl), c.end-c.start)
				}
				if c.expect < -1 || c.expect >= len(src) {
					t.Fatalf("%s: candidate %d expects a name at %d of %d bytes", lang, i, c.expect, len(src))
				}
				if c.name == "" {
					t.Fatalf("%s: candidate %d has no name", lang, i)
				}
				prev = c.end
			}
			if err := sameLines(src, maskCandidates(src, cands)); err != nil {
				t.Fatalf("%s: macro mask moved text: %v", lang, err)
			}
		}
	})
}

// FuzzSpanMasks drives every language's construct finder (spanMasks) and
// source normaliser (sourceNormalizers): each is a same-length rewrite, so
// its spans lie inside the text and the rewritten text keeps the source's
// length and line feeds.
func FuzzSpanMasks(f *testing.F) {
	for _, s := range []string{
		"let inline f x = (^T : (member M : int) x)\n///\nlet y = 1\n",
		"/// doc\nclass A {\n  def f() {}\n}\n",
		"@available(*, unavailable) func f() {}\n",
		"X := $()\nall:\n\techo $(X)\n",
		"#if js\nclass A {}\n#end\n",
		"open import Data.Nat using (ℕ)\n",
		"using x = foo();\nawait using y = bar();\n",
		"abstract /* c */\nabstract class A\n",
		"f() {\n  case $x in\n  a) ;;\n  esac\n}\n",
		"program-id. p.\nprocedure division.\n  exec sql commit end-exec. *> c\n",
		"      CALL S(A,\n     &  'b')\nC x\n",
		"class A\n  macro m(x)\n    def {{x}}\n  end\n  {% if x %}\nend\n",
		"caveat c(a ipaddress) { a1 == 'x\"' } // 'c\n",
	} {
		f.Add(uint8(0), []byte(s))
	}
	var names []string
	for n := range spanMasks {
		names = append(names, n)
	}
	for n := range sourceNormalizers {
		names = append(names, "norm:"+n)
	}
	for n := range lineRewriters {
		names = append(names, "lines:"+n)
	}
	sort.Strings(names)
	f.Fuzz(func(t *testing.T, which uint8, src []byte) {
		if len(src) > 1<<16 {
			t.Skip()
		}
		name := names[int(which)%len(names)]
		if lang, ok := strings.CutPrefix(name, "norm:"); ok {
			norm := sourceNormalizers[lang]
			in := bytes.Clone(src)
			if err := sameLines(src, norm(src)); err != nil {
				t.Fatalf("%s moved text: %v", name, err)
			}
			if !bytes.Equal(in, src) {
				t.Fatalf("%s changed its input", name)
			}
			return
		}
		if lang, ok := strings.CutPrefix(name, "lines:"); ok {
			in := bytes.Clone(src)
			out, columns, _ := lineRewriters[lang]("a.f", src)
			if out != nil && bytes.Count(out, []byte("\n")) != bytes.Count(src, []byte("\n")) {
				t.Fatalf("%s changed the number of lines", name)
			}
			if !bytes.Equal(in, src) {
				t.Fatalf("%s changed its input", name)
			}
			lines := bytes.Split(src, []byte("\n"))
			for i, line := range bytes.Split(out, []byte("\n")) {
				if columns == nil || out == nil {
					break
				}
				if c := columns(i+1, len(line)); c < 0 || c > len(lines[i]) {
					t.Fatalf("%s: the end of line %d maps to column %d of %d", name, i+1, c, len(lines[i]))
				}
			}
			return
		}
		spans := spanMasks[name].find(src)
		for i, s := range spans {
			if s.start < 0 || s.start+len(s.repl) > len(src) {
				t.Fatalf("%s: span %d at %d of %d bytes outside %d bytes", name, i, s.start, len(s.repl), len(src))
			}
		}
		if err := sameLines(src, applyMaskSpans(src, spans)); err != nil {
			t.Fatalf("%s: mask moved text: %v", name, err)
		}
	})
}

// FuzzLineShape drives the line-shape fallback's reader for every language
// that has one. A match names a definition at a keyword inside the line,
// after its indentation, and the dead-line scan covers every line.
func FuzzLineShape(f *testing.F) {
	for _, s := range []string{
		"sub foo {", "  package Foo::Bar;", "sub name;", "func f() {", "  @objc public class func g()",
		"class A extends B {", "def f(x):", "\tfn main() {", "=pod\nsub x {\n=cut\n__END__\nsub y {",
		"sub\tfoo($$) {}\r", "@attr(x) func", "private static def run = {",
	} {
		f.Add(uint8(0), []byte(s))
	}
	var langs []string
	for l := range lineShapeRules {
		langs = append(langs, l)
	}
	sort.Strings(langs)
	f.Fuzz(func(t *testing.T, which uint8, text []byte) {
		if len(text) > 1<<14 {
			t.Skip()
		}
		lang := langs[int(which)%len(langs)]
		rule := lineShapeRules[lang]
		lines := bytes.Split(text, []byte{'\n'})
		if rule.dead != nil {
			if dead := rule.dead(lines); dead != nil && len(dead) != len(lines) {
				t.Fatalf("%s: %d dead flags for %d lines", lang, len(dead), len(lines))
			}
		}
		for i, line := range lines {
			c, ok := matchShape(rule, line)
			if !ok {
				continue
			}
			if c.name == "" || c.tagKind == "" {
				t.Fatalf("%s: line %q matched with name %q kind %q", lang, line, c.name, c.tagKind)
			}
			if c.indent < 0 || c.col < c.indent || c.col >= len(line) {
				t.Fatalf("%s: line %q matched at column %d, indent %d", lang, line, c.col, c.indent)
			}
			if !bytes.Contains(line[c.col:], []byte(c.name)) {
				t.Fatalf("%s: name %q is not on line %q after column %d", lang, c.name, line, c.col)
			}
			if rule.braces {
				if end := braceEnd(lines, i, c.indent, len(lines)); end < i+1 || end > len(lines) {
					t.Fatalf("%s: brace end %d for a definition on line %d of %d", lang, end, i+1, len(lines))
				}
			}
		}
	})
}

// FuzzSFCSplit drives the single-file-component splitter: every script block
// lies inside the text with its attributes and body inside the element, the
// blocks are in order without overlap, and the markup-only copy keeps the
// source's length and line feeds.
func FuzzSFCSplit(f *testing.F) {
	for _, s := range []string{
		"<template><Badge /></template>\n<script setup lang=\"ts\">import Badge from './Badge.vue'\n</script>\n<style>a{}</style>",
		"<script context=\"module\">export const x = 1</script>\n<script>let y</script>",
		"<!-- <script>no</script> -->\n<script>yes()</script>",
		"<script setup lang=\"ts\" generic=\"T extends Array<string>\">const a: T = []</script>",
		"<SCRIPT>x</SCRIPT><script>",
		"<!--",
		"{#snippet row(item)}<td>{item}</td>{/snippet}<script>let a</script>",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		if len(src) > 1<<16 {
			t.Skip()
		}
		blocks := scriptBlocks(src)
		prev := 0
		for i, b := range blocks {
			if len(b) < 6 || b[0] < prev || b[1] > len(src) || b[0] > b[2] || b[2] > b[3] || b[3] > b[4] || b[4] > b[5] || b[5] > b[1] {
				t.Fatalf("block %d has indexes %v after %d in %d bytes", i, b, prev, len(src))
			}
			prev = b[1]
		}
		if err := sameLines(src, markupOnly(src, blocks)); err != nil {
			t.Fatalf("markup copy moved text: %v", err)
		}
		_, _ = componentSymbol("src/Fuzz.vue", src)
		for _, s := range svelteSnippets(src, blocks) {
			if s.Range.Start.Line < 1 || s.Range.End.Line < s.Range.Start.Line {
				t.Fatalf("snippet %q at %+v", s.Name, s.Range)
			}
		}
		imports := []Import{{Path: "./Badge.vue", Alias: "Badge"}, {Path: "./x", Alias: "Row"}}
		refs, _ := templateComponents(src, blocks, imports)
		lines := lineLens(src)
		for _, r := range refs {
			if err := checkRange(lines, r.Range); err != nil {
				t.Fatalf("template component %q: %v", r.Name, err)
			}
		}
	})
}
