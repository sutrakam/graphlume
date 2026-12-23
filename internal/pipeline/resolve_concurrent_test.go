package pipeline

import (
	"context"
	"reflect"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/infer"
)

// concurrentFixtures are the trees the concurrent pass is held to the serial
// one on: the determinism corpus (one file per language), the fixtures whose
// calls go through function values and returned functions (the parse the pass
// runs ahead), inheritance for the second pass, and a Go module of more files
// than one page holds.
func concurrentFixtures(t *testing.T) map[string]map[string]string {
	out := map[string]map[string]string{
		"determinism":   determinismCorpus(),
		"handlers":      handlersTree(),
		"returned-ts":   returnedTSFixture(),
		"returned-java": returnedJavaFixture(),
		"ruby":          rubyFixture(),
		"cpp":           cppFixture(),
		"php":           phpFixture(),
		"swift":         swiftFixture(),
		"same-line":     sameLineFixture,
	}
	if !testing.Short() {
		out["go-module"] = syntheticGoModule(700)
	}
	return out
}

// TestConcurrentResolveMatchesSerial is the guard on resolve_concurrent.go:
// the pass that parses ahead and writes on its own goroutine must leave the
// run the serial pass leaves, symbol for symbol, edge for edge and outcome for
// outcome, and report the same figures. Each tree is resolved serially once
// and concurrently twenty times, with a small batch so the writer takes many.
func TestConcurrentResolveMatchesSerial(t *testing.T) {
	const runs = 20
	ctx := context.Background()
	for name, tree := range concurrentFixtures(t) {
		t.Run(name, func(t *testing.T) {
			serial := newHarness(t, tree)
			want, err := Resolve(ctx, serial.reg, serial.runID, ResolveOptions{RepoRoot: serial.root, BatchSize: 32, Serial: true})
			if err != nil {
				t.Fatal(err)
			}

			h := newHarness(t, tree)
			opts := ResolveOptions{RepoRoot: h.root, BatchSize: 32}
			if !concurrentResolve(ctx, h.reg, opts) {
				t.Skip("this store or machine resolves serially; nothing to compare")
			}
			for i := 0; i < runs; i++ {
				got, err := Resolve(ctx, h.reg, h.runID, opts)
				if err != nil {
					t.Fatalf("run %d: %v", i, err)
				}
				if !sameStats(got, want) {
					t.Fatalf("run %d: figures differ\nconcurrent: %+v\nserial:     %+v", i, got, want)
				}
				if !compareOracle(t, name, h, serial, registry.OracleOptions{}) {
					t.Fatalf("run %d: the concurrent pass left a different run than the serial pass", i)
				}
				// Back to unresolved, as `graphlume resolve` does before it
				// binds again.
				if _, _, err := h.reg.ResetHeuristicResolutions(ctx, h.runID); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// sameStats compares two passes' figures. TruncatedNames is the candidate
// cache's own count and is compared with the rest.
func sameStats(a, b infer.Stats) bool { return reflect.DeepEqual(a, b) }

// TestResolveWriterStopsAtItsFirstError: a batch that cannot be written fails
// the pass, and nothing after it is written.
func TestResolveWriterStopsAtItsFirstError(t *testing.T) {
	h := newHarness(t, map[string]string{"a.py": "def f():\n    pass\n\ndef g():\n    f()\n"})
	ctx, cancel := context.WithCancel(context.Background())
	w := startResolveWriter(ctx, h.reg, h.runID)
	cancel() // every write from here fails
	bad := resolveBatch{outcomes: []registry.RefOutcome{{RefID: 1, Resolution: registry.ResolutionAmbiguous}}}
	_ = w.submit(bad)
	_ = w.submit(bad)
	n, err := w.close()
	if err == nil {
		t.Fatal("a write under a cancelled context reported no error")
	}
	if n != 0 {
		t.Errorf("%d edges reported written by a writer that wrote none", n)
	}
}
