package pipeline

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/pkg/model"
)

// A text file over index.max_file_bytes keeps its text in full-text search
// and a line-level scan of its definitions, and is marked oversized: it is
// not parsed, so the scan is below a parse's confidence, and an answer can
// say which kind of file it came from.
func TestOversizedFileSearchable(t *testing.T) {
	root := t.TempDir()
	pad := strings.Repeat("// padding line that makes the file large\n", 60000) // ~2.5 MiB
	src := "package big\n\n" + pad + "func NeedleFunc(a int) int {\n\treturn a\n}\n\ntype NeedleType struct{}\n"
	writeTree(t, root, map[string]string{"big.go": src})
	r := runnerFor(t, root, Options{})
	if int64(len(src)) <= r.walker.MaxFileSize() {
		t.Fatalf("fixture is %d bytes, not over the %d limit", len(src), r.walker.MaxFileSize())
	}

	found, err := r.walker.Walk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var d fs.Discovered
	for _, f := range found {
		if filepath.Base(f.Path) == "big.go" {
			d = f
		}
	}
	if d.Skipped || !d.Oversized {
		t.Fatalf("big.go: skipped=%v oversized=%v (%s), want read and marked oversized", d.Skipped, d.Oversized, d.SkipReason)
	}
	facts, _ := r.processFile(context.Background(), d)
	if got := model.ParseReasonOf(facts.File.ParseStatus, facts.File.ParseError); got != model.ParseReasonOversized {
		t.Fatalf("reason = %q (%q), want oversized", got, facts.File.ParseError)
	}
	if !model.TextIndexed(facts.File.ParseStatus, facts.File.ParseError) {
		t.Error("an oversized file's text is not indexed for search")
	}
	if !strings.Contains(string(facts.Content), "NeedleFunc") {
		t.Error("the text of the oversized file was not kept")
	}
	names := map[string]model.EntityKind{}
	for _, s := range facts.Symbols {
		names[s.Name] = s.Kind
		if s.Confidence != model.ConfidenceMedium {
			t.Errorf("%s: confidence %q, want medium (line scan, not a parse)", s.Name, s.Confidence)
		}
	}
	if names["NeedleFunc"] != model.KindFunction || names["NeedleType"] != model.KindClass {
		t.Errorf("scanned definitions = %v, want NeedleFunc (function) and NeedleType (class)", names)
	}
	if facts.File.ContentHash == "" {
		t.Error("an oversized file's hash was not recorded")
	}
}

// A C file over the limit, a vendored single-header library, is parsed in
// pieces cut at top-level boundaries: its definitions are parsed ones and its
// calls are read, where any other language gets the line scan.
func TestOversizedCFileIsParsedInPieces(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	for i := 0; b.Len() < 5<<20/2; i++ {
		fmt.Fprintf(&b, "static int big_f%d(int x)\n{\n    /* padding so that the file is large enough to be over the limit */\n    return big_f%d(x) + 1;\n}\n\n", i, i+1)
	}
	writeTree(t, root, map[string]string{"big.h": b.String()})
	r := runnerFor(t, root, Options{})
	found, err := r.walker.Walk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var d fs.Discovered
	for _, f := range found {
		if filepath.Base(f.Path) == "big.h" {
			d = f
		}
	}
	if !d.Oversized {
		t.Fatalf("big.h: oversized=%v (%s), want read and marked oversized", d.Oversized, d.SkipReason)
	}
	facts, _ := r.processFile(context.Background(), d)
	if got := model.ParseReasonOf(facts.File.ParseStatus, facts.File.ParseError); got != model.ParseReasonOversized {
		t.Fatalf("reason = %q (%q), want oversized", got, facts.File.ParseError)
	}
	if !strings.Contains(facts.File.ParseError, "parsed in") {
		t.Errorf("parse error %q does not say the file was parsed in pieces", facts.File.ParseError)
	}
	calls := 0
	for _, ref := range facts.References {
		if ref.Name == "big_f1" && ref.Range.Start.Line == 4 {
			calls++
		}
	}
	if calls != 1 {
		t.Errorf("the call of big_f1 on line 4 was read %d times, want 1", calls)
	}
	defs := 0
	for _, s := range facts.Symbols {
		if strings.HasPrefix(s.Name, "big_f") {
			defs++
		}
	}
	if defs < 1000 {
		t.Errorf("%d definitions read, want every function of the file", defs)
	}
}
