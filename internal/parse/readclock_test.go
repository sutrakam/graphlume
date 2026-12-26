package parse

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/grammarset"
	"github.com/sutrakam/graphlume/pkg/model"
)

func readingParser(t *testing.T, language string, reading time.Duration) *genericParser {
	t.Helper()
	entry := grammarset.DetectLanguageByName(language)
	if entry == nil {
		t.Fatalf("no %s grammar", language)
	}
	cfg := defaultParserConfig
	cfg.reading = reading
	p := newGenericParser(*entry, cfg)
	if p.initErr != nil {
		t.Fatal(p.initErr)
	}
	return p
}

// matlabNestedCalls is one function of n lines, each assigning a name and
// calling two functions, one inside the other.
func matlabNestedCalls(n int) []byte {
	var b strings.Builder
	b.WriteString("function out = big(x)\n")
	for i := range n {
		fmt.Fprintf(&b, "a%d = foo%d(x%d, bar%d(y%d));\n", i, i, i, i, i)
	}
	b.WriteString("out = a1;\nend\n")
	return []byte(b.String())
}

// dClasses is n classes, each with a private section and calls.
func dClasses(n int) []byte {
	var b strings.Builder
	b.WriteString("module big;\n")
	for i := range n {
		fmt.Fprintf(&b, "class C%d {\nprivate:\n  int a;\n  int f(int x) { return g(x); }\npublic:\n  int g(int x) { return f(x); }\n}\n", i)
	}
	return []byte(b.String())
}

// TestReadingATreeIsLinear: a file whose every statement names something is
// read in time proportional to its length. Each of these took minutes when a
// scope was searched again for every name in it.
func TestReadingATreeIsLinear(t *testing.T) {
	for _, c := range []struct {
		language, file string
		src            []byte
		refs           int
	}{
		{"matlab", "big.m", matlabNestedCalls(3000), 6000},
		{"d", "big.d", dClasses(1500), 3000},
	} {
		t.Run(c.language, func(t *testing.T) {
			res, err := readingParser(t, c.language, 10*time.Second*probeScale).Parse(context.Background(), c.file, c.src)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != StatusOK || len(res.References) < c.refs {
				t.Errorf("status %s (%v) with %d references, want ok and at least %d", res.Status, res.Err, len(res.References), c.refs)
			}
		})
	}
}

// TestReadingATreeIsOnTheClock: in every language, a tree that takes too long to
// read is given up, says that it depends on the run, and leaves no half-read
// facts behind.
func TestReadingATreeIsOnTheClock(t *testing.T) {
	many := func(line string) []byte {
		var b strings.Builder
		for i := range 300 {
			b.WriteString(strings.ReplaceAll(line, "#", fmt.Sprint(i)) + "\n")
		}
		return []byte(b.String())
	}
	for language, c := range map[string]struct {
		file string
		src  []byte
	}{
		"matlab": {"a.m", matlabNestedCalls(300)},
		"d":      {"a.d", append([]byte("module a;\n"), many("int f#(int x) { return g(x); }")...)},
		"go":     {"a.go", append([]byte("package a\n"), many("func f#(x int) int { return g(x) }")...)},
		"python": {"a.py", many("def f#(x):\n    return g(x)\n")},
		"c":      {"a.c", many("int f#(int x) { return g(x); }")},
	} {
		t.Run(language, func(t *testing.T) {
			res, err := readingParser(t, language, time.Nanosecond).Parse(context.Background(), c.file, c.src)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != StatusPartial || res.Err == nil || !model.ParseErrorDependsOnRun(res.Err.Error()) {
				t.Errorf("status %s, err %v: want a partial result that depends on the run", res.Status, res.Err)
			}
			if len(res.Symbols)+len(res.References)+len(res.Imports) != 0 {
				t.Errorf("%d symbols, %d references and %d imports from a tree half read", len(res.Symbols), len(res.References), len(res.Imports))
			}
		})
	}
	readClocks.Range(func(any, any) bool { t.Error("a clock outlived its tree"); return false })
}
