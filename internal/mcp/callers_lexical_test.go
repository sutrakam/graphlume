package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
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

// manyCallerFiles is Render called from n files: in each, line 4 is a call
// the index recorded and line 5 one it did not.
func manyCallerFiles(t *testing.T, n int) (root string, seed func(*indexBuilder)) {
	t.Helper()
	root = lexicalRepo(t, "package p\n")
	for i := 0; i < n; i++ {
		src := "package p\n\nfunc F" + strconv.Itoa(i) + "() {\n\tRender()\n\tRender()\n}\n"
		if err := os.WriteFile(filepath.Join(root, "f"+strconv.Itoa(i)+".go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, func(b *indexBuilder) {
		lexicalIndex(b)
		for i := 0; i < n; i++ {
			path, name := "f"+strconv.Itoa(i)+".go", "F"+strconv.Itoa(i)
			b.file(path, "go", 6, fn(name, 3, 6))
			b.call(symKey(path, name, 3), symKey("lib.go", "Render", 3), "Render", "", path, 4, model.ConfidenceHigh)
		}
	}
}

// The recorded edges into the target are read once and split by file, and a
// target with more edges than one read returns falls back to a read per
// file. Either way the candidates are exactly the lines with no edge.
func TestCallersLexicalKnownEdgesAcrossFiles(t *testing.T) {
	parallelTest(t)
	const n = 6
	root, seed := manyCallerFiles(t, n)
	for _, tc := range []struct {
		name  string
		limit int
	}{{"one read", lexicalKnownEdges}, {"a read per file", 3}} {
		fs := serverFor(t, seed, withRepoRoot(root))
		fs.srv.lexicalKnownEdges = tc.limit
		_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
		got := map[string]bool{}
		for _, c := range wireResponse(t, res).LexicalCandidates {
			got[c.Path+":"+strconv.Itoa(c.Line)] = true
		}
		if len(got) != n {
			t.Errorf("%s: %d candidates, want %d (line 5 of each file): %v", tc.name, len(got), n, got)
		}
		for i := 0; i < n; i++ {
			if !got["f"+strconv.Itoa(i)+".go:5"] {
				t.Errorf("%s: f%d.go:5 has no edge and is not a candidate: %v", tc.name, i, got)
			}
		}
	}
}

// The scan's file list is read from the index once per index state: a second
// call reads it from memory, and a file removed from the index is gone from
// the next call's list.
func TestCallersLexicalFileListFollowsTheIndex(t *testing.T) {
	parallelTest(t)
	root, seed := manyCallerFiles(t, 3)
	fs := serverFor(t, seed, withRepoRoot(root))
	ctx := context.Background()
	run, err := fs.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first, err := fs.srv.indexFileList(ctx, run.ID)
	if err != nil || len(first) != 6 {
		t.Fatalf("file list: %v %v", first, err)
	}
	again, _ := fs.srv.indexFileList(ctx, run.ID)
	if &again[0] != &first[0] {
		t.Error("the list was read from the index again though the index did not change")
	}
	if err := fs.reg.DeleteFile(ctx, run.ID, "f1.go", registry.AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	after, err := fs.srv.indexFileList(ctx, run.ID)
	if err != nil || len(after) != 5 {
		t.Fatalf("after the index dropped a file the list has %d files, want 5 (%v)", len(after), err)
	}
	for _, f := range after {
		if f.Path == "f1.go" {
			t.Error("a file the index no longer holds is still listed")
		}
	}
	_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
	for _, c := range wireResponse(t, res).LexicalCandidates {
		if c.Path == "f1.go" {
			t.Errorf("the scan read a file the index dropped: %+v", c)
		}
	}
}

// Enough files that the readers share the check of what is cached: every
// file comes back, none is read twice, and an edit to one is seen.
func TestLexicalFilesChecksManyFiles(t *testing.T) {
	parallelTest(t)
	const n = lexicalCheckBatch*3 + 7
	root, seed := manyCallerFiles(t, n)
	fs := serverFor(t, seed, withRepoRoot(root))
	paths := make([]string, 0, n)
	for i := 0; i < n; i++ {
		paths = append(paths, "f"+strconv.Itoa(i)+".go")
	}
	deadline := time.Now().Add(time.Minute)
	reads := func() int {
		fs.srv.lexical.mu.Lock()
		defer fs.srv.lexical.mu.Unlock()
		return fs.srv.lexical.reads
	}
	if got := fs.srv.lexicalFiles(paths, deadline); len(got) != n || reads() != n {
		t.Fatalf("first scan: %d files returned, %d read, want %d of each", len(got), reads(), n)
	}
	got := fs.srv.lexicalFiles(paths, deadline)
	if len(got) != n || reads() != n {
		t.Fatalf("second scan: %d files returned, %d read in all; want %d and none read again", len(got), reads(), n)
	}
	for _, p := range paths {
		if e := got[p]; !e.ok || !strings.Contains(string(e.file.Src), "Render()") {
			t.Fatalf("%s came back wrong: %+v", p, e)
		}
	}
	edited := filepath.Join(root, "f100.go")
	if err := os.WriteFile(edited, []byte("package p\n\n// edited, and longer than it was before the edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = fs.srv.lexicalFiles(paths, deadline)
	if reads() != n+1 || strings.Contains(string(got["f100.go"].file.Src), "Render()") {
		t.Errorf("after one edit %d files were read in all (want %d) and f100.go reads %q", reads(), n+1, got["f100.go"].file.Src)
	}
}

// A file whose name marks it as secret-bearing is never scanned, on the scan
// that reads it or on a later one that takes it from memory.
func TestCallersLexicalSkipsSecretBearingFilesEveryScan(t *testing.T) {
	parallelTest(t)
	root := lexicalRepo(t, "package p\n\nfunc Other() {\n\tRender()\n}\n")
	if err := os.WriteFile(filepath.Join(root, "server.pem.go"), []byte("package p\n\nfunc K() {\n\tRender()\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fs := serverFor(t, func(b *indexBuilder) {
		lexicalIndex(b)
		b.file("server.pem.go", "go", 6)
	}, withRepoRoot(root))
	if e := fs.srv.lexicalFiles([]string{"server.pem.go", "caller.go"}, time.Now().Add(time.Minute)); !e["server.pem.go"].secret || e["caller.go"].secret {
		t.Fatalf("secret marks: server.pem.go=%v caller.go=%v", e["server.pem.go"].secret, e["caller.go"].secret)
	}
	for scan := 1; scan <= 2; scan++ {
		_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
		cands := wireResponse(t, res).LexicalCandidates
		if len(cands) != 1 || cands[0].Path != "caller.go" {
			t.Errorf("scan %d: candidates %+v, want caller.go:4 alone", scan, cands)
		}
	}
}

// A file whose text the index holds and that does not name the target is not
// read; one edited after it was indexed is, because the index no longer says
// what it holds.
func TestCallersLexicalReadsOnlyFilesThatMayHoldTheName(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	when := time.Unix(1_700_000_000, 0)
	text := map[string]string{
		"lib.go":    "package p\n\nfunc Render() {}\n\nfunc Page() {\n\tRender()\n}\n",
		"caller.go": "package p\n\nfunc Other() {\n\tRender()\n}\n",
		"quiet.go":  "package p\n\nfunc Quiet() {\n\tHammer()\n}\n",
	}
	for name, src := range text {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(root, name), when, when); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		var ids [2]int64 // Render, and Page, whose call is recorded
		for _, name := range []string{"caller.go", "lib.go", "quiet.go"} {
			f := model.File{Path: name, Language: "go", ContentHash: "h-" + name, ParseStatus: "ok",
				SizeBytes: int64(len(text[name])), ModTimeUnix: when.Unix()}
			id, err := w.AddFile(ctx, &f)
			if err != nil {
				panic(err)
			}
			if err := w.IndexFileText(ctx, id, name, text[name]); err != nil {
				panic(err)
			}
			if name == "lib.go" {
				for i, sym := range []string{"Render", "Page"} {
					s := model.Symbol{FileID: id, Kind: model.KindFunction, Name: sym, FQN: "p." + sym,
						Range:      model.Range{Start: model.Position{Line: 3 + 2*i}, End: model.Position{Line: 3 + 4*i}},
						Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
					if ids[i], err = w.AddSymbol(ctx, &s); err != nil {
						panic(err)
					}
				}
			}
		}
		if err := w.Flush(ctx); err != nil {
			panic(err)
		}
		if err := w.Close(); err != nil {
			panic(err)
		}
		if _, err := reg.AddResolvedEdges(ctx, runID, []model.Edge{{SrcID: ids[1], DstID: ids[0], Kind: model.EdgeCalls,
			Confidence: model.ConfidenceHigh, Evidence: model.Evidence{FilePath: "lib.go",
				Range: model.Range{Start: model.Position{Line: 6}}, Source: model.SourceSourceCode}}}); err != nil {
			panic(err)
		}
	}
	fs := newFullServer(t, seed, withRepoRoot(root))
	ask := func() []string {
		t.Helper()
		_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Render"})
		var at []string
		for _, c := range wireResponse(t, res).LexicalCandidates {
			at = append(at, c.Path+":"+strconv.Itoa(c.Line))
		}
		return at
	}
	if got := ask(); strings.Join(got, " ") != "caller.go:4" {
		t.Errorf("candidates %v, want caller.go:4", got)
	}
	if got := fs.srv.lexical.reads; got != 2 {
		t.Errorf("%d files read, want the 2 that name Render", got)
	}

	// Same size, a later time: Hammer() became Render().
	quiet := filepath.Join(root, "quiet.go")
	if err := os.WriteFile(quiet, []byte(strings.Replace(text["quiet.go"], "Hammer", "Render", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ask(); strings.Join(got, " ") != "caller.go:4 quiet.go:4" {
		t.Errorf("after the edit: candidates %v, want quiet.go:4 too", got)
	}
}
