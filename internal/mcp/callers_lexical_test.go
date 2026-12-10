package mcp

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// lexicalRepo writes a Go source tree under a temp root: lib.go defines
// Render and calls it once (indexed), caller.go calls it on the lines given.
func lexicalRepo(t *testing.T, callerBody string) string {
	t.Helper()
	root := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("lib.go", "package p\n\nfunc Render() {}\n\nfunc Page() {\n\tRender()\n}\n")
	write("caller.go", callerBody)
	return root
}

func lexicalIndex(b *indexBuilder) {
	b.file("lib.go", "go", 8, fn("Render", 3, 3), fn("Page", 5, 7))
	b.file("caller.go", "go", 40)
	b.call(symKey("lib.go", "Page", 5), symKey("lib.go", "Render", 3), "Render", "", "lib.go", 6, model.ConfidenceHigh)
	b.wellBound("go", ".go")
}

func TestCallersLexicalCandidates(t *testing.T) {
	root := lexicalRepo(t, "package p\n\nfunc Other(f func()) {\n\tf = Render\n\tx := Render ()\n\t// Render() in a comment\n\trenderer()\n\tRender()\n}\n")
	fs := serverFor(t, lexicalIndex, withRepoRoot(root))
	_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
	r := wireResponse(t, res)
	got := map[string]bool{}
	for _, c := range r.LexicalCandidates {
		if c.Label != "lexical" {
			t.Errorf("candidate not labelled lexical: %+v", c)
		}
		got[c.Path+":"+strconv.Itoa(c.Line)] = true
	}
	if len(got) != 2 || !got["caller.go:5"] || !got["caller.go:8"] {
		t.Errorf("want lexical candidates at caller.go:5 and :8 only, got %v", got)
	}
}

func TestCallersLexicalScanBounded(t *testing.T) {
	body := "package p\n\nfunc Other() {\n" + strings.Repeat("\tRender()\n", 20) + "}\n"
	root := lexicalRepo(t, body)

	old := lexicalMaxMatches
	lexicalMaxMatches = 5
	t.Cleanup(func() { lexicalMaxMatches = old })
	fs := serverFor(t, lexicalIndex, withRepoRoot(root))
	_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
	r := wireResponse(t, res)
	if len(r.LexicalCandidates) != 5 || !strings.Contains(strings.Join(r.Notes, "\n"), "stopped at 5 matches") {
		t.Errorf("match cap not applied or not said: %d candidates, notes %q", len(r.LexicalCandidates), r.Notes)
	}

	lexicalMaxMatches = old
	oldBudget := lexicalBudget
	lexicalBudget = time.Nanosecond
	t.Cleanup(func() { lexicalBudget = oldBudget })
	_, res = answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
	r = wireResponse(t, res)
	if !strings.Contains(strings.Join(r.Notes, "\n"), "stopped after the time budget") {
		t.Errorf("time budget not said: %q", r.Notes)
	}
}

func TestCallersLexicalAgrees(t *testing.T) {
	root := lexicalRepo(t, "package p\n\nfunc Other() {\n\trenderer()\n}\n")
	fs := serverFor(t, lexicalIndex, withRepoRoot(root))
	_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
	r := wireResponse(t, res)
	if len(r.LexicalCandidates) != 0 {
		t.Errorf("unexpected candidates: %+v", r.LexicalCandidates)
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "the lexical scan agrees") {
		t.Errorf("agreement not said: %q", r.Notes)
	}
}

func TestCallersLexicalHonoursWithinAndFirstPage(t *testing.T) {
	root := lexicalRepo(t, "package p\n\nfunc Other() {\n\tRender()\n}\n")
	fs := serverFor(t, lexicalIndex, withRepoRoot(root))
	_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render", "within": "lib.go"})
	if r := wireResponse(t, res); len(r.LexicalCandidates) != 0 {
		t.Errorf("within=lib.go still scanned caller.go: %+v", r.LexicalCandidates)
	}
	_, res = answer(t, fs.sess, "callers", map[string]any{"name": "Render", "offset": 1})
	if r := wireResponse(t, res); len(r.LexicalCandidates) != 0 {
		t.Errorf("a later page ran the lexical scan again: %+v", r.LexicalCandidates)
	}
}

// The lexical candidates come from the working tree, not the index: an etag
// for callers must move when they do.
func TestCallersEtagFollowsLexicalCandidates(t *testing.T) {
	root := lexicalRepo(t, "package p\n\nfunc Other() {\n}\n")
	fs := serverFor(t, lexicalIndex, withRepoRoot(root), withProfile("compact"))
	args := map[string]any{"action": "callers", "name": "Render"}
	tag := etagOf(t, etagCall(t, fs, args))
	if tag == "" {
		t.Fatal("callers answer carries no etag")
	}
	if err := os.WriteFile(filepath.Join(root, "caller.go"), []byte("package p\n\nfunc Other() {\n\tRender()\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args["if_none_match"] = tag
	if text := resultText(etagCall(t, fs, args)); strings.Contains(text, "not_modified") {
		t.Fatalf("not_modified answered although the lexical candidates changed:\n%s", text)
	}
}
