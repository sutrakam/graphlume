package pipeline

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
)

// failingRegistry makes its parsers fail, with no symbols, on any source that
// contains "BROKEN", for the first failFor parses of such a source.
type failingRegistry struct {
	inner   parse.Registry
	failFor int64
	broken  atomic.Int64
}

func (r *failingRegistry) ForFile(p string) parse.Parser { return r.wrap(r.inner.ForFile(p)) }
func (r *failingRegistry) ForLanguage(l string) parse.Parser {
	return r.wrap(r.inner.ForLanguage(l))
}
func (r *failingRegistry) Languages() []string { return r.inner.Languages() }
func (r *failingRegistry) wrap(p parse.Parser) parse.Parser {
	if p == nil {
		return nil
	}
	return failingParser{Parser: p, r: r}
}

type failingParser struct {
	parse.Parser
	r *failingRegistry
}

func (p failingParser) Parse(ctx context.Context, path string, src []byte) (*parse.Result, error) {
	if strings.Contains(string(src), "BROKEN") && p.r.broken.Add(1) <= p.r.failFor {
		return &parse.Result{Language: p.Language(), Status: parse.StatusFailed}, nil
	}
	return p.Parser.Parse(ctx, path, src)
}

func vanishSync(t *testing.T, h *harness, parsers parse.Registry) IncrementalStats {
	t.Helper()
	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{Parsers: parsers})
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

func TestVanishedSymbolsBlockPublish(t *testing.T) {
	h := newHarness(t, map[string]string{"a.go": "package p\n\nfunc Keep() {}\n"})
	reg := &failingRegistry{inner: parse.NewRegistry(), failFor: 1 << 30}
	h.write("a.go", "package p\n\n// BROKEN\nfunc Keep() {}\n")
	stats := vanishSync(t, h, reg)
	if len(stats.VanishedKept) != 1 || stats.VanishedKept[0] != "a.go" {
		t.Fatalf("VanishedKept = %v, want [a.go]", stats.VanishedKept)
	}
	if _, ok := h.symbolNames()["Keep"]; !ok {
		t.Error("the old symbols were replaced by an empty parse")
	}
	// Still differs from the index, so the next pass finds it again.
	if again := vanishSync(t, h, &failingRegistry{inner: parse.NewRegistry()}); again.Modified != 1 {
		t.Errorf("the next pass did not retry the file: %+v", again)
	}
}

func TestVanishedSymbolsRetryOnce(t *testing.T) {
	h := newHarness(t, map[string]string{"a.go": "package p\n\nfunc Keep() {}\n"})
	reg := &failingRegistry{inner: parse.NewRegistry(), failFor: 1}
	h.write("a.go", "package p\n\n// BROKEN\nfunc Keep() {}\nfunc More() {}\n")
	stats := vanishSync(t, h, reg)
	if len(stats.VanishedKept) != 0 {
		t.Fatalf("a retry that parsed was still blocked: %v", stats.VanishedKept)
	}
	if _, ok := h.symbolNames()["More"]; !ok {
		t.Error("the retried parse was not published")
	}
}

func TestRealDeletionPublishes(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc Gone() {}\n",
		"b.go": "package p\n\nfunc Other() {}\n",
	})
	h.remove("a.go")
	h.write("b.go", "package p\n")
	stats := vanishSync(t, h, parse.NewRegistry())
	if len(stats.VanishedKept) != 0 {
		t.Fatalf("a real deletion was blocked: %v", stats.VanishedKept)
	}
	names := h.symbolNames()
	if _, ok := names["Gone"]; ok {
		t.Error("deleted file's symbol survived")
	}
	if _, ok := names["Other"]; ok {
		t.Error("an emptied file (clean parse) kept its symbols")
	}
}
