package pattern

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func search(t *testing.T, lang, snippet string, files map[string]string, lim Limits) Result {
	t.Helper()
	p, err := Compile(lang, snippet)
	if err != nil {
		t.Fatalf("Compile(%s, %q): %v", lang, snippet, err)
	}
	s := NewSearch(p, lim)
	for _, path := range sortedKeys(files) {
		if !s.File(context.Background(), path, []byte(files[path])) {
			break
		}
	}
	return s.Result()
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func lines(r Result) []int {
	var out []int
	for _, m := range r.Matches {
		out = append(out, m.Line)
	}
	return out
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A call snippet ending in ";" matches the call only where it stands as a
// statement: its result is ignored. Assigned, returned or passed-on results
// are not matches.
func TestPatternMatchesIgnoredResult(t *testing.T) {
	cases := []struct {
		lang, snippet, path, src string
		want                     []int
	}{
		{"go", "os.Remove($P);", "a.go", `package a

import "os"

func f(p string) error {
	os.Remove(p)
	err := os.Remove(p)
	if err != nil {
		return err
	}
	_ = os.Remove(p)
	go os.Remove(p)
	os.Remove("x") // ignored again
	return os.Remove(p)
}
`, []int{6, 13}},
		{"typescript", "fs.unlink($P);", "a.ts", `import * as fs from "fs";
fs.unlink(p);
const r = fs.unlink(p);
await fs.unlink(q)
function g() { return fs.unlink(p); }
fs.unlink(z)
`, []int{2, 6}},
		{"python", "os.remove($P);", "a.py", `import os
os.remove(p)
r = os.remove(p)
def f():
    os.remove(q)
    return os.remove(p)
`, []int{2, 5}},
	}
	for _, c := range cases {
		t.Run(c.lang, func(t *testing.T) {
			r := search(t, c.lang, c.snippet, map[string]string{c.path: c.src}, Limits{})
			if got := lines(r); !sameInts(got, c.want) {
				t.Fatalf("ignored-result matches at lines %v, want %v (%+v)", got, c.want, r.Matches)
			}
			if r.Truncated {
				t.Fatalf("a small search was reported truncated: %v", r.Reasons)
			}
			if r.Matches[0].Captures["P"] == "" {
				t.Fatalf("placeholder P captured nothing: %+v", r.Matches[0])
			}
			// Without the ";" the call matches wherever it appears.
			anywhere := search(t, c.lang, strings.TrimSuffix(c.snippet, ";"), map[string]string{c.path: c.src}, Limits{})
			if len(anywhere.Matches) <= len(r.Matches) {
				t.Fatalf("the expression pattern found %d matches, want more than the statement pattern's %d", len(anywhere.Matches), len(r.Matches))
			}
		})
	}
}

// $$$ matches zero or more nodes in a row: arguments of any count, and the
// statements of a block.
func TestPatternSequencePlaceholder(t *testing.T) {
	src := `package a

func f() {
	log(1)
	log()
	log(1, 2, 3)
	if err != nil {
		cleanup()
		return nil
	}
	if err != nil {
	}
	if err != nil {
		return err
	}
}
`
	files := map[string]string{"a.go": src}
	r := search(t, "go", "log($$$ARGS)", files, Limits{})
	if got := lines(r); !sameInts(got, []int{4, 5, 6}) {
		t.Fatalf("log($$$ARGS) matched lines %v, want [4 5 6]", got)
	}
	if got := r.Matches[2].Captures["ARGS"]; got != "1, 2, 3" {
		t.Fatalf("ARGS captured %q, want %q", got, "1, 2, 3")
	}
	if got, ok := r.Matches[1].Captures["ARGS"]; !ok || got != "" {
		t.Fatalf("ARGS on an empty argument list: %q (bound %v), want an empty capture", got, ok)
	}

	r = search(t, "go", "if err != nil { $$$BODY\n return nil }", files, Limits{})
	if got := lines(r); !sameInts(got, []int{7}) {
		t.Fatalf("guard ending in return nil matched lines %v, want [7]", got)
	}
	if got := r.Matches[0].Captures["BODY"]; got != "cleanup()" {
		t.Fatalf("BODY captured %q, want cleanup()", got)
	}

	r = search(t, "go", "if err != nil { $$$ }", files, Limits{})
	if got := lines(r); !sameInts(got, []int{7, 11, 13}) {
		t.Fatalf("any guard matched lines %v, want [7 11 13], an empty block included", got)
	}

	// The same name twice must match the same text.
	r = search(t, "python", "$A == $A", map[string]string{"a.py": "x == x\nx == y\n"}, Limits{})
	if got := lines(r); !sameInts(got, []int{1}) {
		t.Fatalf("$A == $A matched lines %v, want [1]", got)
	}
}

// Every bound that stops a search, or keeps part of a file unread, is
// reported: the result says it is truncated and why.
func TestPatternBounds(t *testing.T) {
	var b strings.Builder
	b.WriteString("package a\nfunc f() {\n")
	for i := 0; i < 50; i++ {
		b.WriteString("\tlog(1)\n")
	}
	b.WriteString("}\n")
	files := map[string]string{"a.go": b.String(), "b.go": b.String(), "c.go": b.String()}

	cases := []struct {
		name   string
		lim    Limits
		reason string
	}{
		{"matches", Limits{MaxMatches: 10}, "matches:"},
		{"files", Limits{MaxFiles: 1}, "files:"},
		{"nodes", Limits{MaxNodes: 40}, "nodes:"},
		{"file size", Limits{MaxFileBytes: 64}, "file size:"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := search(t, "go", "log($X)", files, c.lim)
			if !r.Truncated {
				t.Fatalf("a search capped by %s was not reported truncated (%d matches)", c.name, len(r.Matches))
			}
			found := false
			for _, why := range r.Reasons {
				found = found || strings.HasPrefix(why, c.reason)
			}
			if !found {
				t.Fatalf("reasons %v do not name the %s bound", r.Reasons, c.name)
			}
		})
	}
	if r := search(t, "go", "log($X)", files, Limits{MaxMatches: 10}); len(r.Matches) != 10 {
		t.Fatalf("MaxMatches 10 kept %d matches", len(r.Matches))
	}
	if r := search(t, "go", "log($X)", files, Limits{}); r.Truncated || len(r.Matches) != 150 {
		t.Fatalf("the default bounds: %d matches, truncated %v %v; want 150, not truncated", len(r.Matches), r.Truncated, r.Reasons)
	}
}

// A rewrite is a plan: the new content is computed, nothing is written, and
// the source bytes the plan was made from are left as they were.
func TestPatternRewriteIsPlanOnly(t *testing.T) {
	src := "package a\n\nfunc f() {\n\tlog(1)\n\tx := log(2, 3)\n\t_ = x\n}\n"
	p, err := Compile("go", "log($$$A)")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(src)
	s := NewSearch(p, Limits{})
	s.File(context.Background(), "a.go", data)
	res := s.Result()
	rw, err := p.Rewriter("logf(ctx, $$$A)")
	if err != nil {
		t.Fatal(err)
	}
	plan := rw.Plan(res)
	if !plan.Applyable() || len(plan.Files) != 1 {
		t.Fatalf("plan = %+v, want one applyable file", plan)
	}
	want := "package a\n\nfunc f() {\n\tlogf(ctx, 1)\n\tx := logf(ctx, 2, 3)\n\t_ = x\n}\n"
	if got := string(plan.Files[0].After); got != want {
		t.Fatalf("planned content:\n%s\nwant:\n%s", got, want)
	}
	if string(data) != src || string(plan.Files[0].Before) != src {
		t.Fatal("planning a rewrite changed the source bytes it was given")
	}
	if plan.Files[0].Sites != 2 || !sameInts(plan.Files[0].Lines, []int{4, 5}) {
		t.Fatalf("sites %d lines %v, want 2 at [4 5]", plan.Files[0].Sites, plan.Files[0].Lines)
	}
	if _, err := p.Rewriter("logf($B)"); !errors.Is(err, ErrRewrite) {
		t.Fatalf("a template naming an uncaptured placeholder: %v, want ErrRewrite", err)
	}
}

// A rewrite whose result does not parse is refused by the parse gate, and a
// plan holding such a file cannot be applied.
func TestPatternRewriteRefusesParseError(t *testing.T) {
	for _, c := range []struct{ lang, path, src, snippet, tmpl string }{
		{"go", "a.go", "package a\n\nfunc f() {\n\tlog(1)\n}\n", "log($X)", "log($X"},
		{"python", "a.py", "log(1)\n", "log($X)", "log($X))"},
		{"typescript", "a.ts", "log(1);\n", "log($X)", "log({$X)"},
	} {
		t.Run(c.lang, func(t *testing.T) {
			p, err := Compile(c.lang, c.snippet)
			if err != nil {
				t.Fatal(err)
			}
			s := NewSearch(p, Limits{})
			s.File(context.Background(), c.path, []byte(c.src))
			rw, err := p.Rewriter(c.tmpl)
			if err != nil {
				t.Fatal(err)
			}
			plan := rw.Plan(s.Result())
			if len(plan.Files) != 1 || plan.Files[0].Refused == "" {
				t.Fatalf("a rewrite that breaks the syntax was not refused: %+v", plan.Files)
			}
			if plan.Applyable() {
				t.Fatal("a plan with a refused file reports itself applyable")
			}
			if err := ParseGate(c.lang)([]byte(c.src)); err != nil {
				t.Fatalf("the gate refused the original, valid file: %v", err)
			}
		})
	}
}

func TestPatternCompileRefusals(t *testing.T) {
	for _, c := range []struct {
		lang, snippet string
		want          error
	}{
		{"go", "   ", ErrEmpty},
		{"go", "$X", ErrOnlyHoles},
		{"go", "$$$A", ErrOnlyHoles},
		{"go", "foo(", ErrNoParse},
		{"cobol", "x", ErrUnsupported},
		{"go", strings.Repeat("x", MaxSnippetBytes+1), ErrTooLarge},
	} {
		if _, err := Compile(c.lang, c.snippet); !errors.Is(err, c.want) {
			t.Errorf("Compile(%s, %.20q) = %v, want %v", c.lang, c.snippet, err, c.want)
		}
	}
}

// Hostile snippets compile or are refused, and their search ends within its
// bounds; nothing panics.
func FuzzPattern(f *testing.F) {
	for _, s := range []string{
		"foo($$$A)", "$$$A $$$B $$$C", "if $A { $$$B }", "$A($$$B, $$$C, $$$D)",
		"func $F($$$P) { $$$B }", "$A == $A", "{{{{", "$$$$$$$", "f(" + strings.Repeat("$$$A, ", 30) + ")",
	} {
		f.Add(s)
	}
	src := []byte("package a\nfunc f(a, b, c int) {\n\tfoo(a, b, c, a, b, c)\n\tif a == a { foo() }\n}\n" +
		strings.Repeat("func g() { foo(1, 2, 3, 4, 5, 6, 7, 8, 9) }\n", 40))
	f.Fuzz(func(t *testing.T, snippet string) {
		p, err := Compile("go", snippet)
		if err != nil {
			return
		}
		start := time.Now()
		s := NewSearch(p, Limits{MaxNodes: 200_000, FileTimeout: 500 * time.Millisecond})
		s.File(context.Background(), "a.go", src)
		_ = s.Result()
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("snippet %q took %s, past its bounds", snippet, d)
		}
	})
}
