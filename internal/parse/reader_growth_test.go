package parse

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestReadersOfTextGrowWithTheFile: a reader written by hand looks at each part of a
// file a bounded number of times, whatever the file holds. Text four times as
// long may take about four times the processor time; it took sixteen where each
// opening mark, or each end tag, looked through the rest of the file again.
func TestReadersOfTextGrowWithTheFile(t *testing.T) {
	jinja := func(src []byte) { jinja2Tags(context.Background(), src) }
	for _, tc := range []struct {
		name  string
		n     int
		build func(n int) string
		read  func(src []byte)
	}{
		{"jinja2 raw, expressions closed at the end", 20000, func(n int) string { return "{% raw %}" + strings.Repeat("{{ ", n) + "}}" }, jinja},
		{"jinja2 raw, tags closed at the end", 5000, func(n int) string { return "{% raw %}" + strings.Repeat("{% ", n) + "%}" }, jinja},
		{"jinja2 raw blocks with no end", 20000, func(n int) string { return strings.Repeat("{% raw %}", n) }, jinja},
		{"jinja2 end tags of another kind", 5000, func(n int) string {
			return strings.Repeat("{% block a %}", n) + strings.Repeat("{% endmacro %}", n)
		}, jinja},
		{"jinja2 nested blocks", 20000, func(n int) string {
			return strings.Repeat("{% block a %}", n) + strings.Repeat("{% endblock %}", n)
		}, jinja},
		{"jinja2 expressions with no end", 20000, func(n int) string { return strings.Repeat("{{ {% ", n) }, jinja},
		{"crystal macros with no end", 5000, func(n int) string { return strings.Repeat("macro a\n", n) }, func(src []byte) { crystalWithoutMacros(src) }},
		{"crystal macros on one line", 2000, func(n int) string { return strings.Repeat("private macro ", n) }, func(src []byte) { crystalWithoutMacros(src) }},
		{"cobol blocks on one line", 5000, func(n int) string {
			return "       PROCEDURE DIVISION.\n       " + strings.Repeat("EXEC SQL X END-EXEC ", n)
		}, func(src []byte) { cobolWithoutExec(src) }},
		{"cairo modifiers with no end", 10000, func(n int) string { return strings.Repeat("pub(", n) + "\n" }, func(src []byte) { cairoWithoutPub(src) }},
		{"squirrel bases named extends", 5000, func(n int) string { return "extends" + strings.Repeat(".extends", n) }, func(src []byte) { squirrelReadable(src) }},
		{"fortran continued lines", 20000, func(n int) string { return "      CALL S(A\n" + strings.Repeat("     &  ,B\n", n) }, func(src []byte) { fortranFreeForm("a.f", src) }},
		{"authzed quotes", 50000, func(n int) string { return strings.Repeat(`'"\`, n) }, func(src []byte) { authzedReadable(src) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireLinear(t, tc.n, tc.build, tc.read)
		})
	}
}

// requireLinear compares the least processor time read takes for text of n parts
// and of 4n.
func requireLinear(t *testing.T, n int, build func(int) string, read func([]byte)) {
	t.Helper()
	least := func(src []byte) time.Duration {
		best := time.Duration(0)
		for i := range 5 {
			start := processCPU()
			read(src)
			if took := processCPU() - start; i == 0 || took < best {
				best = took
			}
		}
		return best
	}
	one, four := []byte(build(n)), []byte(build(4*n))
	requireGrowth(t, n, 4*n, func() (time.Duration, time.Duration) { return least(one), least(four) })
}

// requireGrowth fails when the work for `many` parts takes more than nine times
// that for `few`, a quarter of them, in every one of a few measurements. A busy
// machine makes one measurement slow, not all; a reader that looks through the
// file again for each part takes sixteen times as long in each.
func requireGrowth(t *testing.T, few, many int, measure func() (small, large time.Duration)) {
	t.Helper()
	var small, large time.Duration
	for range 5 {
		small, large = measure()
		t.Logf("%d parts: %v, %d parts: %v", few, small, many, large)
		// Below the floor a difference is the clock's.
		if large <= 9*max(small, 10*time.Millisecond/9) {
			return
		}
	}
	t.Errorf("%d parts took %v and %d took %v, more than nine times as long", few, small, many, large)
}

// TestTemplateReaderStopsWhenCancelled: the reader looks at its context, so a file
// that is cancelled is not read to the end.
func TestTemplateReaderStopsWhenCancelled(t *testing.T) {
	src := []byte(strings.Repeat("{% block a %}{% endblock %}\n", 20000))
	ctx, cancel := context.WithCancel(context.Background())
	if n := len(jinja2Tags(ctx, src)); n != 20000 {
		t.Fatalf("%d blocks, want 20000", n)
	}
	cancel()
	if n := len(jinja2Tags(ctx, src)); n >= 4096 {
		t.Errorf("%d blocks read after the context was done, want it to stop", n)
	}
}

// TestRawBlockIsJumpedOver: what stands in a raw block is no tag, whatever it looks
// like, and a raw block with no end takes the rest of the file.
func TestRawBlockIsJumpedOver(t *testing.T) {
	for src, want := range map[string]string{
		"{% raw %}{{ {% block a %} {# {%- endraw -%}{% block b %}{% endblock %}":                      "b",
		"{% raw %}{% block a %}{% endblock %}":                                                        "",
		"{% block a %}{% raw %}{% endblock %}{% endraw %}{% endblock %}{% macro m() %}{% endmacro %}": "a m",
		"{% block a %}{% macro m() %}{% endblock %}{% endmacro %}{% block b %}":                       "a m b",
		"{%block a%}{%+ endblock %}{% blocks b %}{% block 1 %}":                                       "a",
	} {
		var got []string
		for _, tag := range jinja2Tags(context.Background(), []byte(src)) {
			got = append(got, tag.Name)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: read %q, want %q", src, got, want)
		}
	}
}

// TestManyNamesInOneDeclaration: the declaration of a name is read once, not once
// for each name it declares, and so is the list of a file's types.
func TestManyNamesInOneDeclaration(t *testing.T) {
	list := func(n int) string { return "int a" + strings.Repeat(", a", n) + ";\n" }
	for _, tc := range []struct {
		language, path string
		build          func(n int) string
	}{
		{"arduino", "a.ino", list},
		{"d", "a.d", list},
		{"haxe", "A.hx", func(n int) string {
			return "abstract A(Int) {\n" + strings.Repeat("function f() {}\n", n) + "}\n"
		}},
	} {
		t.Run(tc.language, func(t *testing.T) {
			p, err := parserForLanguage(tc.language)
			if err != nil {
				t.Fatal(err)
			}
			by := p.(*genericParser)
			refine := definitionRefiners[tc.language]
			least := func(n int) (time.Duration, int) {
				src := []byte(tc.build(n))
				by, tree, _, err := by.parseTree(context.Background(), src)
				if err != nil || tree == nil {
					t.Fatalf("parse: %v", err)
				}
				defer tree.Release()
				tags, _, err := by.tagTree(tree, src)
				if err != nil {
					t.Fatal(err)
				}
				best := time.Duration(0)
				for i := range 5 {
					start := processCPU()
					refine(tree.RootNode(), by.lang, tc.path, src, tags)
					if took := processCPU() - start; i == 0 || took < best {
						best = took
					}
				}
				return best, len(tags)
			}
			requireGrowth(t, 1000, 4000, func() (time.Duration, time.Duration) {
				small, few := least(1000)
				large, many := least(4000)
				if few < 1000 || many < 4000 {
					t.Errorf("%d and %d tags: the names were not read", few, many)
				}
				return small, large
			})
		})
	}
}
