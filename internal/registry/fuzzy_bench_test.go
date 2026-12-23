package registry

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// fuzzyBenchRegistry is a committed 50,000-definition run on an on-disk
// store, the shape a long-lived server answers from.
func fuzzyBenchRegistry(b *testing.B) (*Registry, int64) {
	b.Helper()
	db := openDiskStore(b, filepath.Join(b.TempDir(), "index.db"))
	b.Cleanup(func() { _ = db.Close() })
	r := New(db)
	writeBenchRun(b, r)
	cur, err := r.CurrentRun(context.Background())
	if err != nil {
		b.Fatal(err)
	}
	return r, cur.ID
}

// BenchmarkFuzzySymbolsRepeated is one "did you mean" asked again and again.
func BenchmarkFuzzySymbolsRepeated(b *testing.B) {
	r, run := fuzzyBenchRegistry(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := r.FuzzySymbols(ctx, run, "handelThing42", "", 10); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkFuzzyCandidateNames is the part a name cache would save: the read
// of the run's names (with the in-memory trigram match, which stays).
func BenchmarkFuzzyCandidateNames(b *testing.B) {
	r, run := fuzzyBenchRegistry(b)
	ctx := context.Background()
	q := store.FoldName("handelThing42")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := r.fuzzyCandidateNames(ctx, run, q, ""); err != nil {
			b.Fatal(err)
		}
	}
}
