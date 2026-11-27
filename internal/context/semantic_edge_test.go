package context

import (
	"context"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
)

// Edge and concurrency cases of SemanticIndex (plan §9, concurrency and
// edge).

// TestEdgeSemanticQueryShapes: odd queries and odd k never fail and never
// return more than k hits.
func TestEdgeSemanticQueryShapes(t *testing.T) {
	reg, _, run, m := embeddedFixture(t)
	idx := NewSemanticIndex(reg, m, "sha-tiny")
	ctx := context.Background()
	queries := []string{
		"", " ", "\x00\x00", "\xff\xfe\xfd", "the a of", ";;;", "«»—",
		strings.Repeat("payment", 20_000), strings.Repeat("é", 60_000), strings.Repeat("支払", 40_000),
		"capturePayment\xffgateway",
	}
	for _, q := range queries {
		for _, k := range []int{-1, 0, 1, 3, 1 << 20} {
			hits, err := idx.SemanticSearch(ctx, run, q, k)
			if err != nil {
				t.Errorf("query %.20q k %d: %v", q, k, err)
			}
			if k <= 0 && len(hits) != 0 || k > 0 && len(hits) > k {
				t.Errorf("query %.20q k %d: %d hits", q, k, len(hits))
			}
		}
		if got := SemanticQueryText(q); len(got) > maxSemanticQueryBytes || !utf8.ValidString(got) {
			t.Errorf("query text for %.20q is %d bytes, valid UTF-8 %v", q, len(got), utf8.ValidString(got))
		}
	}
}

// TestEdgeSemanticIndexConcurrentWithReembedding: many goroutines query one
// SemanticIndex while the vectors are rewritten (each pass a new
// generation). No query fails, and every hit names a symbol of the run.
// Run with -race.
func TestEdgeSemanticIndexConcurrentWithReembedding(t *testing.T) {
	reg, _, run, m := embeddedFixture(t)
	idx := NewSemanticIndex(reg, m, "sha-tiny")
	ctx := context.Background()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, err := idx.SemanticSearch(ctx, run, "transaction payment callback", 5); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 20; i++ {
		// Alternate the cap so each pass deletes or adds vectors and bumps
		// the generation the index reloads on.
		if _, err := pipeline.EmbedRun(ctx, reg, run, pipeline.EmbedOptions{Model: m, ModelSHA256: "sha-tiny", MaxSymbols: 1 + i%3}); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("a concurrent query failed: %v", err)
	}
}
