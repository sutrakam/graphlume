package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func TestFTSQueryTurnsPunctuationIntoPhrases(t *testing.T) {
	parallelTest(t)
	cases := []struct {
		raw, want string
		rewritten []string
	}{
		// A plain word is a one-word phrase: what it always was.
		{"handler", `"handler"`, nil},
		{"two words", `"two" "words"`, nil},
		// The punctuation an identifier query carries.
		{"errors.New", `"errors New"`, []string{"errors New"}},
		{"Utils::chooseHandler", `"Utils chooseHandler"`, []string{"Utils chooseHandler"}},
		{"$this->handler", `"this handler"`, []string{"this handler"}},
		{"ptr->next", `"ptr next"`, []string{"ptr next"}},
		{"#include", `"include"`, []string{"include"}},
		{"@Override", `"Override"`, []string{"Override"}},
		{"$scope", `"scope"`, []string{"scope"}},
		{"get_user", `"get user"`, []string{"get user"}},
		{"a.b.c d", `"a b c" "d"`, []string{"a b c"}},
		// The engine's own syntax, kept where it is valid.
		{"alpha OR beta", `"alpha" OR "beta"`, nil},
		{"alpha AND beta NOT gamma", `"alpha" AND "beta" NOT "gamma"`, nil},
		{"hand*", `"hand"*`, nil},
		{`"exact phrase" other`, `"exact phrase" "other"`, nil},
		// The same syntax where it would be an error: treated as words, or dropped.
		{"OR alpha", `"OR" "alpha"`, nil},
		{"alpha OR", `"alpha" "OR"`, nil},
		{"alpha AND ->", `"alpha" "AND"`, nil},
		{"NOT", `"NOT"`, nil},
		// Nothing to search for.
		{"->", "", nil},
		{"::", "", nil},
		{"  ", "", nil},
		{`"`, "", nil},
		{`a"b`, `"a" "b"`, nil},
	}
	for _, tc := range cases {
		got, rewritten := ftsQuery(tc.raw)
		if got != tc.want {
			t.Errorf("ftsQuery(%q) = %s, want %s", tc.raw, got, tc.want)
		}
		if strings.Join(rewritten, "|") != strings.Join(tc.rewritten, "|") {
			t.Errorf("ftsQuery(%q) rewritten = %q, want %q", tc.raw, rewritten, tc.rewritten)
		}
	}
}

func seedSearchable(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	add := func(path, lang, text string) {
		f := model.File{Path: path, Language: lang, ContentHash: "h-" + path, ParseStatus: "ok"}
		id, err := w.AddFile(ctx, &f)
		if err != nil {
			panic(err)
		}
		if err := w.IndexFileText(ctx, id, path, text); err != nil {
			panic(err)
		}
	}
	add("gin.go", "go", "func fail() error {\n\treturn errors.New(\"boom\")\n}\n")
	add("src/Client.php", "php", "<?php\n$handler = Utils::chooseHandler();\n$this->handler = $handler;\n")
	add("list.c", "c", "#include <stdio.h>\nvoid walk(struct node *ptr) { ptr = ptr->next; }\n")
	add("src/Service.java", "java", "class Service {\n  @Override\n  public void run() {}\n}\n")
	add("unrelated.go", "go", "package unrelated\n// nothing of interest\n")
	_ = w.Flush(ctx)
	_ = w.Close()
}

// TestSearchCodeAcceptsThePunctuationIdentifiersCarry: each of these failed as
// `error_code: internal ... fts5: syntax error`, with the hint to fall back to
// search.
func TestSearchCodeAcceptsThePunctuationIdentifiersCarry(t *testing.T) {
	parallelTest(t)
	sess := newTestServer(t, seedSearchable)

	cases := []struct{ query, wantPath string }{
		{"errors.New", "gin.go"},
		{"Utils::chooseHandler", "src/Client.php"},
		{"$this->handler", "src/Client.php"},
		{"ptr->next", "list.c"},
		{"#include", "list.c"},
		{"@Override", "src/Service.java"},
		{"$handler", "src/Client.php"},
		{"stdio.h", "list.c"},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			text, res := answer(t, sess, "search", map[string]any{"query": tc.query})
			if res.IsError {
				t.Fatalf("search failed on %q:\n%s", tc.query, text)
			}
			if strings.Contains(text, "error_code") {
				t.Errorf("answer carries an error code:\n%s", text)
			}
			if !strings.Contains(text, "- file  "+tc.wantPath) {
				t.Errorf("%q did not find %s:\n%s", tc.query, tc.wantPath, text)
			}
			if strings.Contains(text, "- file  unrelated.go") {
				t.Errorf("%q matched a file that holds none of its words:\n%s", tc.query, text)
			}
		})
	}

	// Adjacent words, not merely both present: `errors.New` must not match a
	// file that says "new errors" somewhere.
	if text, _ := answer(t, sess, "search", map[string]any{"query": "New.errors"}); !strings.Contains(text, "0 file(s)") {
		t.Errorf("a phrase matched with its words in the wrong order:\n%s", text)
	}
}

func TestSearchCodeSaysWhatItSearchedFor(t *testing.T) {
	parallelTest(t)
	sess := newTestServer(t, seedSearchable)
	text, _ := answer(t, sess, "search", map[string]any{"query": "errors.New"})
	if !strings.Contains(text, `Searched for "errors New" as adjacent words`) {
		t.Errorf("the answer does not say the query was read as a phrase:\n%s", text)
	}
	plain, _ := answer(t, sess, "search", map[string]any{"query": "errors"})
	if strings.Contains(plain, "Searched for") {
		t.Errorf("a plain word was reported as rewritten:\n%s", plain)
	}
}

// TestSearchCodeWithNothingToSearchForIsGuidance: a query of punctuation alone
// has no word in it. That is the caller's to fix and is not a malfunction.
func TestSearchCodeWithNothingToSearchForIsGuidance(t *testing.T) {
	parallelTest(t)
	sess := newTestServer(t, seedSearchable)
	for _, q := range []string{"->", "::", "...", "$", "@#"} {
		text, res := answer(t, sess, "search", map[string]any{"query": q})
		if res.IsError {
			t.Errorf("query %q is flagged isError:\n%s", q, text)
		}
		if !strings.Contains(firstLine(text), "Nothing to search for") {
			t.Errorf("query %q: first line = %q", q, firstLine(text))
		}
	}
}

// TestSearchCodeLimitIsClampedNotReset: limit=500 must not return the default
// twenty.
func TestSearchCodeLimitIsClampedNotReset(t *testing.T) {
	parallelTest(t)
	sess := newTestServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, _ := reg.NewWriter(ctx, runID)
		for i := 0; i < 60; i++ {
			f := model.File{Path: "f" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".go",
				Language: "go", ContentHash: "h", ParseStatus: "ok"}
			id, err := w.AddFile(ctx, &f)
			if err != nil {
				panic(err)
			}
			_ = w.IndexFileText(ctx, id, f.Path, "needle here\n")
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	})
	def, _ := answer(t, sess, "search", map[string]any{"query": "needle"})
	if n := rowCount(def); n != defaultSearchItems {
		t.Errorf("default carried %d files, want %d", n, defaultSearchItems)
	}
	if !strings.Contains(def, "more match") || !strings.Contains(def, "truncated:") {
		t.Errorf("a cut search does not say more files match:\n%s", def)
	}
	all, _ := answer(t, sess, "search", map[string]any{"query": "needle", "limit": 500})
	if n := rowCount(all); n != 60 {
		t.Errorf("limit=500 carried %d of 60 files", n)
	}
	if strings.Contains(all, "truncated:") {
		t.Errorf("a complete search says it was cut:\n%s", all)
	}
}

// TestClipSearchQuery: the cap falls on a character boundary and never
// leaves half a word as the last term.
func TestClipSearchQuery(t *testing.T) {
	parallelTest(t)
	if got, cut := clipSearchQuery("short query"); cut || got != "short query" {
		t.Errorf("a short query was cut: %q %v", got, cut)
	}
	long := strings.Repeat("é", maxSearchQueryBytes) // two bytes each, no spaces
	got, cut := clipSearchQuery(long)
	if !cut || len(got) > maxSearchQueryBytes || !utf8.ValidString(got) || len(got) == 0 {
		t.Errorf("cut a long word to %d bytes (valid %v)", len(got), utf8.ValidString(got))
	}
	words := strings.Repeat("abcdefg ", maxSearchQueryBytes/8) + "tail"
	words = words[:maxSearchQueryBytes-3] + "XYZWORD more"
	got, cut = clipSearchQuery(words)
	if !cut || strings.Contains(got, "XYZ") || !strings.HasSuffix(strings.TrimSpace(got), "abcdefg") {
		t.Errorf("the cut left a partial word: ...%q", got[max(0, len(got)-20):])
	}
	match, _ := ftsQuery(strings.Repeat("word ", 100<<10/5))
	if n := strings.Count(match, `"word"`); n > maxSearchQueryBytes/5+1 {
		t.Errorf("ftsQuery of a 100 KB query has %d terms", n)
	}
}

// TestSearchReturnsLines: a matching file comes with the lines that matched,
// at most three, each with its line number.
func TestSearchReturnsLines(t *testing.T) {
	parallelTest(t)
	seed := func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		text := "package pay\n\nfunc a() {}\nfunc Charge() {}\n// Charge once\nfunc b() {}\nx := Charge(1)\ny := Charge(2)\n"
		f := model.File{Path: "pay/charge.go", Language: "go", ContentHash: "h", ParseStatus: "ok"}
		id, err := w.AddFile(ctx, &f)
		if err != nil {
			panic(err)
		}
		if err := w.IndexFileText(ctx, id, f.Path, text); err != nil {
			panic(err)
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	}
	sess := newTestServer(t, seed)
	text, res := answer(t, sess, "search", map[string]any{"query": "Charge"})
	if res.IsError {
		t.Fatal(text)
	}
	for _, want := range []string{"4: func Charge() {}", "5: // Charge once", "7: x := Charge(1)"} {
		if !strings.Contains(text, want) {
			t.Errorf("answer lacks line %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "8: y := Charge(2)") {
		t.Errorf("a fourth matching line was returned:\n%s", text)
	}
	if strings.Contains(text, "3: func a()") {
		t.Errorf("a line that does not match was returned:\n%s", text)
	}
}

// TestDefaultAnswersWithinBound: files with many long matching lines still
// answer within the byte bound, with no more than the default number of files
// and three lines under each.
func TestDefaultAnswersWithinBound(t *testing.T) {
	parallelTest(t)
	seed := func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		long := "widget " + strings.Repeat("padding ", 60) + "\n"
		for i := 0; i < 40; i++ {
			f := model.File{Path: fmt.Sprintf("pkg/f%02d.go", i), Language: "go", ContentHash: fmt.Sprintf("h%d", i), ParseStatus: "ok"}
			id, err := w.AddFile(ctx, &f)
			if err != nil {
				panic(err)
			}
			if err := w.IndexFileText(ctx, id, f.Path, strings.Repeat(long, 30)); err != nil {
				panic(err)
			}
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	}
	sess := newTestServer(t, seed)
	text, res := answer(t, sess, "search", map[string]any{"query": "widget"})
	if res.IsError {
		t.Fatal(text)
	}
	if len(text) > DefaultLimits().MaxTotalBytes {
		t.Errorf("the default answer is %d bytes, over the %d bound", len(text), DefaultLimits().MaxTotalBytes)
	}
	if n := strings.Count(text, "- file  "); n > defaultSearchItems {
		t.Errorf("%d files, want at most %d", n, defaultSearchItems)
	}
	if n := strings.Count(text, ": widget "); n > 3*defaultSearchItems {
		t.Errorf("%d lines, want at most 3 per file", n)
	}
}

// TestSearchWithinLangOffset: within narrows a search to a directory, lang to
// a language, and offset skips the first files so a second page is reachable.
func TestSearchWithinLangOffset(t *testing.T) {
	parallelTest(t)
	sess := newTestServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, _ := reg.NewWriter(ctx, runID)
		add := func(path, lang string) {
			f := model.File{Path: path, Language: lang, ContentHash: "h", ParseStatus: "ok"}
			id, err := w.AddFile(ctx, &f)
			if err != nil {
				panic(err)
			}
			_ = w.IndexFileText(ctx, id, f.Path, "needle here\n")
		}
		add("src/a.go", "go")
		add("src/b.go", "go")
		add("src/c.py", "python")
		add("lib/d.go", "go")
		_ = w.Flush(ctx)
		_ = w.Close()
	})
	has := func(text, p string) bool { return strings.Contains(text, p) }

	in, _ := answer(t, sess, "search", map[string]any{"query": "needle", "within": "src"})
	if rowCount(in) != 3 || has(in, "lib/d.go") {
		t.Errorf("within=src did not narrow to src/:\n%s", in)
	}
	py, _ := answer(t, sess, "search", map[string]any{"query": "needle", "lang": "python"})
	if rowCount(py) != 1 || !has(py, "src/c.py") {
		t.Errorf("lang=python did not narrow to python:\n%s", py)
	}
	both, _ := answer(t, sess, "search", map[string]any{"query": "needle", "within": "src", "lang": "go"})
	if rowCount(both) != 2 || has(both, "c.py") || has(both, "lib/d.go") {
		t.Errorf("within+lang did not intersect:\n%s", both)
	}
	p1, _ := answer(t, sess, "search", map[string]any{"query": "needle", "limit": 2})
	p2, _ := answer(t, sess, "search", map[string]any{"query": "needle", "limit": 2, "offset": 2})
	if rowCount(p1) != 2 || rowCount(p2) != 2 {
		t.Fatalf("pages carry %d and %d files, want 2 and 2:\n%s\n%s", rowCount(p1), rowCount(p2), p1, p2)
	}
	for _, p := range []string{"src/a.go", "src/b.go", "src/c.py", "lib/d.go"} {
		if has(p1, p) == has(p2, p) {
			t.Errorf("%s is on both pages or neither", p)
		}
	}
	if has(p2, "truncated:") {
		t.Errorf("the last page says more files match:\n%s", p2)
	}
	neg, res := answer(t, sess, "search", map[string]any{"query": "needle", "offset": -1})
	if !res.IsError && !strings.Contains(neg, "offset") {
		t.Errorf("negative offset accepted:\n%s", neg)
	}
}

// TestPlainWordsKeepToTheLimit: definitions fill what the files leave of the
// limit, and are not listed when more files match than were asked for.
func TestPlainWordsKeepToTheLimit(t *testing.T) {
	parallelTest(t)
	sess := newTestServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, _ := reg.NewWriter(ctx, runID)
		for i := range 8 {
			f := model.File{Path: fmt.Sprintf("src/f%d.go", i), Language: "go", ContentHash: "h", ParseStatus: "ok"}
			id, err := w.AddFile(ctx, &f)
			if err != nil {
				panic(err)
			}
			_ = w.IndexFileText(ctx, id, f.Path, "get the file from the store\n")
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	})
	for _, limit := range []int{1, 2, 3} {
		out, _ := answer(t, sess, "search", map[string]any{"query": "get the file", "limit": limit})
		if rowCount(out) != limit || strings.Contains(out, "Few files hold") {
			t.Errorf("limit %d: %d rows:\n%s", limit, rowCount(out), out)
		}
	}
}
