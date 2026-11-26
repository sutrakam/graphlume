package semantic

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeEmbedder struct {
	vec   []float32
	delay time.Duration
	err   error
}

func (f fakeEmbedder) EmbedBatch(ctx context.Context, _ []string) ([][]float32, error) {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	return [][]float32{f.vec}, nil
}
func (f fakeEmbedder) ModelID() string { return "fake" }
func (f fakeEmbedder) Dimensions() int { return len(f.vec) }

func TestQuantizeInt8AndCosineRecall(t *testing.T) {
	v1 := []float32{0.9, 0.1, 0.0, 0.2}
	v2 := []float32{0.0, 0.1, 0.9, 0.1}
	q1, s1 := QuantizeInt8(v1)
	q2, s2 := QuantizeInt8(v2)

	sim1 := CosineInt8(v1, q1, s1)
	sim2 := CosineInt8(v1, q2, s2)
	if sim1 <= 0.98 || sim1 <= sim2 {
		t.Fatalf("expected high self-similarity (>0.98) and > unrelated: sim1=%f sim2=%f", sim1, sim2)
	}
}

func TestSemanticSidecarFailOpenOnTimeout(t *testing.T) {
	sc := NewSidecar(fakeEmbedder{delay: 300 * time.Millisecond, vec: []float32{1, 0}}, 40*time.Millisecond)
	q, s := QuantizeInt8([]float32{1, 0})
	corpus := []QuantizedVector{{SymbolID: 1, FilePath: "a.go", Dims: 2, Scale: s, VecInt8: q}}

	start := time.Now()
	seeds, skipped := sc.TopKSeeds(context.Background(), "auth", corpus, 5)
	if !skipped || len(seeds) != 0 {
		t.Fatalf("expected fail-open skip on timeout, got seeds=%+v skipped=%v", seeds, skipped)
	}
	if time.Since(start) > 150*time.Millisecond {
		t.Fatalf("fail-open took too long: %v", time.Since(start))
	}

	scErr := NewSidecar(fakeEmbedder{err: errors.New("ollama down")}, 50*time.Millisecond)
	if _, skipped := scErr.TopKSeeds(context.Background(), "auth", corpus, 5); !skipped {
		t.Fatalf("expected fail-open skip on embedder error")
	}
}
