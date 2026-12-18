package mcp

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/pkg/model"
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
	parallelTest(t)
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
	parallelTest(t)
	body := "package p\n\nfunc Other() {\n" + strings.Repeat("\tRender()\n", 20) + "}\n"
	root := lexicalRepo(t, body)

	fs := serverFor(t, lexicalIndex, withRepoRoot(root))
	fs.srv.lexicalMaxMatches = 5
	_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
	r := wireResponse(t, res)
	if len(r.LexicalCandidates) != 5 || !strings.Contains(strings.Join(r.Notes, "\n"), "stopped at 5 matches") {
		t.Errorf("match cap not applied or not said: %d candidates, notes %q", len(r.LexicalCandidates), r.Notes)
	}

	fs.srv.lexicalMaxMatches = defaultLexicalMaxMatches
	fs.srv.lexicalBudget = time.Nanosecond
	_, res = answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
	r = wireResponse(t, res)
	if !strings.Contains(strings.Join(r.Notes, "\n"), "stopped after the time budget") {
		t.Errorf("time budget not said: %q", r.Notes)
	}
}

func TestCallersLexicalAgrees(t *testing.T) {
	parallelTest(t)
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
	parallelTest(t)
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
	parallelTest(t)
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

// The scan keeps the files it read: a second callers call reads none from
// disk. Reading every file again took the whole 500 ms budget on each call.
func TestCallersLexicalScanKeepsFilesRead(t *testing.T) {
	parallelTest(t)
	root := lexicalRepo(t, "package p\n\nfunc Other() {\n\tRender()\n}\n")
	fs := serverFor(t, lexicalIndex, withRepoRoot(root))
	scan := func() (candidates, reads int) {
		_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
		fs.srv.lexical.mu.Lock()
		defer fs.srv.lexical.mu.Unlock()
		return len(wireResponse(t, res).LexicalCandidates), fs.srv.lexical.reads
	}
	n1, r1 := scan()
	if n1 != 1 || r1 != 2 {
		t.Fatalf("first scan: %d candidates from %d files read, want 1 from lib.go and caller.go", n1, r1)
	}
	if n2, r2 := scan(); n2 != 1 || r2 != r1 {
		t.Errorf("second scan: %d candidates, %d files read in all; want the same answer with none read again", n2, r2)
	}
}

// A kept file is not served once the file on disk differs: an edit is seen
// by the next scan, and a link put in a file's place is read through the
// contained reader, never from the cache.
func TestCallersLexicalCacheSeesAnEdit(t *testing.T) {
	root := lexicalRepo(t, "package p\n\nfunc Other() {\n\tRender()\n}\n")
	fs := serverFor(t, lexicalIndex, withRepoRoot(root))
	deadline := time.Now().Add(time.Minute)
	paths := []string{"caller.go"}
	first := fs.srv.lexicalFiles(paths, deadline)["caller.go"]
	if !first.ok || !strings.Contains(string(first.file.Src), "Render()") {
		t.Fatalf("first read: %+v", first)
	}
	if err := os.WriteFile(filepath.Join(root, "caller.go"), []byte("package p\n\nfunc Other() {}\n// longer than before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := fs.srv.lexicalFiles(paths, deadline)["caller.go"]; strings.Contains(string(got.file.Src), "Render()") {
		t.Error("the cache served the file as it was before the edit")
	}
	outside := filepath.Join(t.TempDir(), "secret.go")
	if err := os.WriteFile(outside, []byte("package p\n// Render() outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(root, "caller.go"))
	if err := os.Symlink(outside, filepath.Join(root, "caller.go")); err != nil {
		t.Skip("no symlinks here")
	}
	if got := fs.srv.lexicalFiles(paths, deadline)["caller.go"]; got.ok {
		t.Errorf("a link leading outside the repository was served: %q", got.file.Src)
	}
}
