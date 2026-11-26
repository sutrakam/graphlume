package semantic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"sort"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/observe"
)

// Embedder produces dense float32 embeddings for symbol signatures/docstrings.
type Embedder interface {
	EmbedBatch(ctx context.Context, texts []string) ([][]float32, error)
	ModelID() string
	Dimensions() int
}

// QuantizedVector stores a scalar-quantized int8 embedding (4x smaller than float32).
type QuantizedVector struct {
	SymbolID int64   `json:"symbol_id"`
	FilePath string  `json:"file_path"`
	TextHash string  `json:"text_hash"`
	Dims     int     `json:"dims"`
	Scale    float32 `json:"scale"`
	VecInt8  []int8  `json:"vec_int8"`
}

// HybridResult is a seed or graph-expanded match from hybrid retrieval.
type HybridResult struct {
	SymbolID       int64   `json:"symbol_id"`
	Name           string  `json:"name"`
	File           string  `json:"file"`
	Line           int     `json:"line"`
	SemanticScore  float32 `json:"semantic_score,omitempty"`
	DiscoveryMode  string  `json:"discovery_mode"` // "exact_lex" | "semantic_seed" | "graph_expanded"
	EdgeConfidence string  `json:"edge_confidence,omitempty"`
}

// HashText returns the sha256 hex digest used for incremental re-embedding.
func HashText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// QuantizeInt8 converts a float32 vector to int8 + scale factor.
func QuantizeInt8(v []float32) (vec []int8, scale float32) {
	if len(v) == 0 {
		return nil, 1
	}
	var maxAbs float32
	for _, x := range v {
		ax := float32(math.Abs(float64(x)))
		if ax > maxAbs {
			maxAbs = ax
		}
	}
	if maxAbs == 0 {
		return make([]int8, len(v)), 1
	}
	scale = maxAbs / 127.0
	out := make([]int8, len(v))
	for i, x := range v {
		q := math.Round(float64(x / scale))
		if q > 127 {
			q = 127
		} else if q < -127 {
			q = -127
		}
		out[i] = int8(q)
	}
	return out, scale
}

// CosineInt8 computes cosine similarity between a float32 query and an int8 vector.
func CosineInt8(q []float32, vec []int8, scale float32) float32 {
	if len(q) == 0 || len(q) != len(vec) {
		return 0
	}
	var dot, normQ, normV float64
	for i := range q {
		fv := float64(vec[i]) * float64(scale)
		fq := float64(q[i])
		dot += fq * fv
		normQ += fq * fq
		normV += fv * fv
	}
	if normQ == 0 || normV == 0 {
		return 0
	}
	return float32(dot / (math.Sqrt(normQ) * math.Sqrt(normV)))
}

// Sidecar wraps an Embedder with a circuit breaker and hard 250ms timeout so
// retrieval fails open to deterministic lexical/AST search when unavailable.
type Sidecar struct {
	embedder Embedder
	breaker  *observe.CircuitBreaker
	timeout  time.Duration
}

// NewSidecar creates a fail-open semantic sidecar.
func NewSidecar(emb Embedder, timeout time.Duration) *Sidecar {
	if timeout <= 0 {
		timeout = 250 * time.Millisecond
	}
	return &Sidecar{
		embedder: emb,
		breaker:  observe.NewCircuitBreaker(),
		timeout:  timeout,
	}
}

// TopKSeeds embeds query and returns up to k top semantic seeds. If the embedder
// is nil, timed out, or circuit-broken, it returns (nil, true) indicating
// semantic_skipped = true for fail-open lexical fallback.
func (s *Sidecar) TopKSeeds(ctx context.Context, query string, corpus []QuantizedVector, k int) (seeds []HybridResult, skipped bool) {
	if s == nil || s.embedder == nil || len(corpus) == 0 || !s.breaker.Allow() {
		return nil, true
	}
	if k <= 0 {
		k = 5
	}
	qCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	vecs, err := s.embedder.EmbedBatch(qCtx, []string{query})
	if err != nil || len(vecs) == 0 {
		s.breaker.RecordFailure()
		return nil, true
	}
	s.breaker.RecordSuccess()

	qVec := vecs[0]
	type scored struct {
		item  QuantizedVector
		score float32
	}
	all := make([]scored, 0, len(corpus))
	for _, c := range corpus {
		all = append(all, scored{item: c, score: CosineInt8(qVec, c.VecInt8, c.Scale)})
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].score > all[j].score
	})
	if len(all) > k {
		all = all[:k]
	}
	out := make([]HybridResult, 0, len(all))
	for _, a := range all {
		out = append(out, HybridResult{
			SymbolID:      a.item.SymbolID,
			File:          a.item.FilePath,
			SemanticScore: a.score,
			DiscoveryMode: "semantic_seed",
		})
	}
	return out, false
}
