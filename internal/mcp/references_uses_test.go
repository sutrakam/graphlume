package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

const noGapKnown = "no gap is known"

func field(name string, line int, owner string) symDef {
	return typ(name, model.KindField, line, line).ownedBy(owner)
}

// fieldReadFourTimes is a field with one recorded write and reads that have no
// reference row, two of them on the line of the write.
func fieldReadFourTimes(b *indexBuilder) {
	b.fileText("f/a.go", "go", strings.Join([]string{
		"package f",
		"type Command struct { SuggestDistance int }",
		"func A(c *Command) int { if c.SuggestDistance <= 0 { c.SuggestDistance = 2 }; return c.SuggestDistance }",
		"func B(c *Command) bool { return c.SuggestDistance > 4 }",
		"",
	}, "\n"), typ("Command", model.KindClass, 2, 2), field("SuggestDistance", 2, "Command"), fn("A", 3, 3), fn("B", 4, 4))
	b.refs = append(b.refs, refDef{path: "f/a.go", name: "SuggestDistance", qualifier: "c", line: 3,
		outcome: "resolved", target: symKey("f/a.go", "SuggestDistance", 2), refKind: "reference.write"})
	b.edge(symKey("f/a.go", "A", 3), symKey("f/a.go", "SuggestDistance", 2), model.EdgeWrites, model.ConfidenceHigh, "f/a.go", 3)
	b.wellBound("go", ".go")
}

// references listed the one write of a field used four times, graded the list
// strong and said no gap was known.
func TestReferencesOfAFieldSayWhenReadsAreMissing(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, fieldReadFourTimes)
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"references", map[string]any{"name": "SuggestDistance"}},
		{"impact", map[string]any{"symbol": "SuggestDistance"}},
	} {
		text := mustAnswer(t, fs, call.tool, call.args)
		first := firstLine(text)
		if !strings.HasPrefix(first, leadIncomplete+" — SuggestDistance: 2 line(s) use its name with no recorded reference") {
			t.Errorf("%s does not open with the uses it may be missing: %q", call.tool, first)
		}
		if strings.Contains(text, noGapKnown) || strings.Contains(text, "verdict: strong") {
			t.Errorf("%s claims a complete list:\n%s", call.tool, text)
		}
		if !strings.Contains(text, "Unconfirmed uses, found by text and not by the index: f/a.go:3, f/a.go:4.") {
			t.Errorf("%s does not name the places:\n%s", call.tool, text)
		}
		if strings.Contains(text, "passed as a value") || strings.Contains(text, "recorded as calls") {
			t.Errorf("%s speaks of a field as of a function:\n%s", call.tool, text)
		}
	}
}

// everyUseRecorded has a constant and a type whose every use is recorded,
// beside the same names in a comment, a string, a document, an import, a
// field of another struct, a local, and a longer name.
func everyUseRecorded(b *indexBuilder) {
	b.fileText("k/k.go", "go", strings.Join([]string{
		"package k",
		"// maxRows bounds a page; see Page.",
		"const maxRows = 5",
		"type Page struct { limit int }",
		"type other struct { limit int }",
		"func use(p *Page) int {",
		"	log(\"maxRows and Page\") // maxRows, Page, p.limit",
		"	limit := maxRowsHard",
		"	p.limit = limit",
		"	return maxRows",
		"}",
		"func (p *Page) reset() { q := other{}; q.limit = 1 }",
		"",
	}, "\n"), typ("maxRows", model.KindConstant, 3, 3), typ("Page", model.KindClass, 4, 4), field("limit", 4, "Page"),
		typ("other", model.KindClass, 5, 5), field("limit", 5, "other"),
		fn("use", 6, 11), method("reset", 12, 12, 0).ownedBy("Page"))
	b.fileText("k/README.md", "markdown", "maxRows and Page and .limit\n")
	use := symKey("k/k.go", "use", 6)
	b.edge(use, symKey("k/k.go", "maxRows", 3), model.EdgeReferences, model.ConfidenceHigh, "k/k.go", 10)
	b.edge(use, symKey("k/k.go", "Page", 4), model.EdgeReferences, model.ConfidenceHigh, "k/k.go", 6)
	b.edge(use, symKey("k/k.go", "limit", 4), model.EdgeWrites, model.ConfidenceHigh, "k/k.go", 9)
	b.edge(symKey("k/k.go", "reset", 12), symKey("k/k.go", "limit", 5), model.EdgeWrites, model.ConfidenceHigh, "k/k.go", 12)
	b.wellBound("go", ".go")
}

func TestReferencesStayCleanWhenEveryUseIsRecorded(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, everyUseRecorded)
	for _, args := range []map[string]any{
		{"name": "maxRows"}, {"name": "Page"}, {"name": "limit", "path": "k/k.go", "line": 4},
	} {
		text := mustAnswer(t, fs, "references", args)
		if !strings.Contains(text, "verdict: strong") || strings.Contains(text, leadIncomplete) || strings.Contains(text, "Unconfirmed") {
			t.Errorf("%v: every use is recorded and the answer doubts it:\n%s", args, text)
		}
	}
}

// Java's constant read by two methods with no reference row: impact said "0
// direct", risk low.
func TestImpactOfAConstantWithUnrecordedReadsIsNotALowRisk(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, func(b *indexBuilder) {
		b.fileText("src/R.java", "java", strings.Join([]string{
			"class R {",
			"  private static final int NUMBER_CHAR_EXP_DIGIT = 7;",
			"  int a() { return NUMBER_CHAR_EXP_DIGIT; }",
			"  boolean b(int x) { return x == NUMBER_CHAR_EXP_DIGIT; }",
			"}", "",
		}, "\n"), typ("R", model.KindClass, 1, 5), field("NUMBER_CHAR_EXP_DIGIT", 2, "R"), method("a", 3, 3, 0), method("b", 4, 4, 1))
		b.wellBound("java", ".java")
	})
	text := mustAnswer(t, fs, "impact", map[string]any{"symbol": "NUMBER_CHAR_EXP_DIGIT"})
	first := firstLine(text)
	if !strings.HasPrefix(first, leadIncomplete) || !strings.Contains(first, "2 line(s) use its name") || !strings.Contains(first, "Risk unknown: no use of the target is recorded") {
		t.Errorf("a constant with unrecorded reads is graded as unused: %q", first)
	}
	if !strings.Contains(text, "src/R.java:3, src/R.java:4") {
		t.Errorf("the reads are not named:\n%s", text)
	}
}

// A compiler's relationship is stored once per line: the list holds every line
// and fewer rows than uses, which the answer says.
func TestReferencesSayWhenALineHoldsMoreUsesThanRows(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, func(b *indexBuilder) {
		b.fileText("f/a.go", "go", "package f\ntype C struct { N int }\nfunc A(c *C) int { return c.N + c.N }\n",
			typ("C", model.KindClass, 2, 2), field("N", 2, "C"), fn("A", 3, 3))
		b.edge(symKey("f/a.go", "A", 3), symKey("f/a.go", "N", 2), model.EdgeReferences, model.ConfidenceExact, "f/a.go", 3)
		b.wellBound("go", ".go")
	})
	text := mustAnswer(t, fs, "references", map[string]any{"name": "N"})
	if !strings.Contains(text, "verdict: proven") || !strings.Contains(text, "1 more use(s) are on lines listed here") {
		t.Errorf("two uses on one line are one row and the answer does not say so:\n%s", text)
	}
}
