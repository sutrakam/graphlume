package pipeline

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/pkg/model"
)

// CLI end-to-end IN-D3: under an explicit memory limit a file whose parse
// would not fit was parsed anyway (a 10 MB Go file took 1.1 GB under
// --memory-limit 256MiB). A file past the allowance is now kept from a whole
// parse, on the full and the incremental path alike: searchable by its text,
// its definitions line-scanned, and the reason names the memory limit and says
// it depends on the run. A file within it, and every file once the bound is
// lifted, is parsed as before.
func TestAFileOverTheParseMemoryAllowanceIsLineScanned(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	b.WriteString("package big\n\nfunc NeedleFunc(a int) int {\n\treturn helper(a)\n}\n\nfunc helper(a int) int { return a }\n")
	for b.Len() < 100<<10 {
		b.WriteString("// padding that makes the file larger than the allowance\n")
	}
	writeTree(t, root, map[string]string{"big.go": b.String(), "small.go": "package big\n\nfunc Small() {}\n"})
	r := runnerFor(t, root, Options{})
	found, err := r.walker.Walk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]fs.Discovered{}
	for _, f := range found {
		byName[filepath.Base(f.Path)] = f
	}

	// A 16 MiB Go heap leaves one parse 8 MiB: about 56 KB of source.
	SetParseMemoryAllowance(64<<20, 16<<20)
	defer SetParseMemoryAllowance(0, 0)

	full, _ := r.processFile(context.Background(), byName["big.go"])
	incr, err := reindexOne(context.Background(), r.walker, parse.NewRegistry(), "big.go", "")
	if err != nil {
		t.Fatal(err)
	}
	for path, facts := range map[string]FileFacts{"full": full, "incremental": incr} {
		if got := model.ParseReasonOf(facts.File.ParseStatus, facts.File.ParseError); got != model.ParseReasonOversized {
			t.Fatalf("%s: reason %q (%q), want oversized", path, got, facts.File.ParseError)
		}
		for _, want := range []string{"memory limit (--memory-limit", model.ParseNoteRunDependent, "line scan"} {
			if !strings.Contains(facts.File.ParseError, want) {
				t.Errorf("%s: parse error %q does not say %q", path, facts.File.ParseError, want)
			}
		}
		if !model.ParseErrorDependsOnRun(facts.File.ParseError) {
			t.Errorf("%s: the refusal is not marked as depending on the run", path)
		}
		if !model.TextIndexed(facts.File.ParseStatus, facts.File.ParseError) || !strings.Contains(string(facts.Content), "NeedleFunc") {
			t.Errorf("%s: the file's text is not kept for search", path)
		}
		var scanned bool
		for _, s := range facts.Symbols {
			if s.Name == "NeedleFunc" && s.Confidence == model.ConfidenceMedium {
				scanned = true
			}
		}
		if !scanned {
			t.Errorf("%s: NeedleFunc was not line-scanned: %v", path, facts.Symbols)
		}
		if len(facts.References) != 0 {
			t.Errorf("%s: %d references from a file that was not parsed", path, len(facts.References))
		}
	}

	small, _ := r.processFile(context.Background(), byName["small.go"])
	if got := model.ParseReasonOf(small.File.ParseStatus, small.File.ParseError); got != model.ParseReasonNone {
		t.Errorf("a file within the allowance: reason %q (%q), want a parse", got, small.File.ParseError)
	}

	SetParseMemoryAllowance(0, 0)
	parsed, _ := r.processFile(context.Background(), byName["big.go"])
	if got := model.ParseReasonOf(parsed.File.ParseStatus, parsed.File.ParseError); got != model.ParseReasonNone || len(parsed.References) == 0 {
		t.Errorf("with no bound: reason %q (%q), %d references; want a parse", got, parsed.File.ParseError, len(parsed.References))
	}
}

// The allowance is what the Go heap's share leaves past WorkerMemoryBase, and
// at least half that share; no limit is no bound.
func TestParseMemoryAllowance(t *testing.T) {
	defer SetParseMemoryAllowance(0, 0)
	for _, c := range []struct{ limit, goHeap, want int64 }{
		{1 << 30, 928 << 20, 672 << 20},
		{256 << 20, 160 << 20, 80 << 20},
		{0, 0, 0},
	} {
		SetParseMemoryAllowance(c.limit, c.goHeap)
		if got, _ := overParseMemory(0); got != c.want {
			t.Errorf("SetParseMemoryAllowance(%d, %d): allowance %d, want %d", c.limit, c.goHeap, got, c.want)
		}
	}
	SetParseMemoryAllowance(256<<20, 160<<20)
	if _, over := overParseMemory(80 << 20 / ParseBytesPerSourceByte); over {
		t.Error("a file at the allowance is refused")
	}
	if _, over := overParseMemory(80<<20/ParseBytesPerSourceByte + 1); !over {
		t.Error("a file past the allowance is admitted")
	}
}
