package context

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"strconv"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// hashEmbedder is a deterministic 256-dimension stand-in for the real model,
// so the query path can be measured at the real shape with no asset.
type hashEmbedder struct{}

func (hashEmbedder) ModelID() string                   { return "bench-256" }
func (hashEmbedder) Dim() int                          { return 256 }
func (hashEmbedder) Embed(text string) semantic.Vector { return hashVector([]byte(text)) }

func hashVector(seed []byte) semantic.Vector {
	v := semantic.Vector{Q: make([]int8, 256), Bits: make([]byte, 32), Tokens: 1}
	var norm int64
	for block := 0; block < 8; block++ {
		sum := sha256.Sum256(append(append([]byte(nil), seed...), byte(block)))
		for i := 0; i < 32; i++ {
			q := int8(sum[i]) // #nosec G115 -- any byte is a valid component here
			v.Q[block*32+i] = q
			norm += int64(q) * int64(q)
			if q > 0 {
				v.Bits[(block*32+i)/8] |= 1 << ((block*32 + i) % 8)
			}
		}
	}
	v.Scale = float32(1 / math.Sqrt(float64(norm)))
	return v
}

// memVectors is an in-memory VectorStore of n vectors.
type memVectors struct {
	ids  []int64
	bits [][]byte
	rows map[int64]registry.StoredEmbedding
}

func newMemVectors(n int) *memVectors {
	m := &memVectors{rows: make(map[int64]registry.StoredEmbedding, n)}
	var seed [8]byte
	for i := 1; i <= n; i++ {
		binary.LittleEndian.PutUint64(seed[:], uint64(i)) // #nosec G115 -- i is positive
		v := hashVector(seed[:])
		q := make([]byte, len(v.Q))
		for j, x := range v.Q {
			q[j] = byte(x) // #nosec G115 -- two's-complement storage
		}
		id := int64(i)
		m.ids = append(m.ids, id)
		m.bits = append(m.bits, v.Bits)
		m.rows[id] = registry.StoredEmbedding{SymbolID: id, Scale: float64(v.Scale), Q: q, Bits: v.Bits}
	}
	return m
}

func (m *memVectors) SemanticMeta(context.Context) (map[string]string, error) {
	return map[string]string{"model_id": "bench-256", "model_sha256": "bench", "dim": "256", "generation": "1"}, nil
}

func (m *memVectors) EmbeddingSigns(context.Context, int64) ([]int64, [][]byte, []string, error) {
	return m.ids, m.bits, make([]string, len(m.ids)), nil
}

func (m *memVectors) Embeddings(_ context.Context, _ int64, ids []int64) (map[int64]registry.StoredEmbedding, error) {
	out := make(map[int64]registry.StoredEmbedding, len(ids))
	for _, id := range ids {
		out[id] = m.rows[id]
	}
	return out, nil
}

// BenchmarkHybridQuery100k is one semantic query over 100,000 stored
// 256-dimension vectors (embed, Hamming shortlist of 200, int8 re-rank,
// top 100) fused with a 100-item lexical list, as the search tool's hybrid
// mode does. The vectors are in memory, so the store's read of the 200
// shortlisted rows is not in the figure.
func BenchmarkHybridQuery100k(b *testing.B) {
	idx := NewSemanticIndex(newMemVectors(100_000), hashEmbedder{}, "bench")
	ctx := context.Background()
	if _, err := idx.SemanticSearch(ctx, 1, "warm the bits", 1); err != nil {
		b.Fatal(err)
	}
	w := search.WeightsFor(search.ShapeNL, true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, err := idx.SemanticSearch(ctx, 1, "where do we charge the card "+strconv.Itoa(i%17), 100)
		if err != nil {
			b.Fatal(err)
		}
		cands := make([]search.Candidate, 0, 200)
		for _, h := range hits {
			cands = append(cands, search.Candidate{ID: h.SymbolID, Ranks: map[search.Signal]int{search.SignalSemantic: h.Rank}})
		}
		for r := 1; r <= 100; r++ {
			cands = append(cands, search.Candidate{ID: int64(r * 997), Ranks: map[search.Signal]int{search.SignalLexical: r}})
		}
		_ = search.Fuse(cands, w)
	}
}

// TestSemanticIndexDeterministicAtScale: 10,000 vectors read in two orders
// give the same hits.
func TestSemanticIndexDeterministicAtScale(t *testing.T) {
	m := newMemVectors(10_000)
	a, err := NewSemanticIndex(m, hashEmbedder{}, "bench").SemanticSearch(context.Background(), 1, "settle the batch", 100)
	if err != nil {
		t.Fatal(err)
	}
	rev := &memVectors{rows: m.rows}
	for i := len(m.ids) - 1; i >= 0; i-- {
		rev.ids = append(rev.ids, m.ids[i])
		rev.bits = append(rev.bits, m.bits[i])
	}
	b, err := NewSemanticIndex(rev, hashEmbedder{}, "bench").SemanticSearch(context.Background(), 1, "settle the batch", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 100 || len(a) != len(b) {
		t.Fatalf("%d and %d hits", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("hit %d differs: %+v vs %+v", i, a[i], b[i])
		}
	}
}
