package semantic

import (
	"encoding/binary"
	"math/bits"
	"math/rand"
	"os"
	"slices"
	"sort"
	"testing"
)

func randomBits(rng *rand.Rand, n int) []byte {
	b := make([]byte, n)
	rng.Read(b)
	return b
}

func TestDotAndHammingMatchNaive(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	for _, dim := range []int{8, 16, 24, 256} {
		a, b := make([]int8, dim), make([]int8, dim)
		for i := range a {
			a[i], b[i] = int8(rng.Intn(255)-127), int8(rng.Intn(255)-127) // #nosec G115 -- in range
		}
		var want int32
		for i := range a {
			want += int32(a[i]) * int32(b[i])
		}
		if got := DotInt8(a, b); got != want {
			t.Errorf("dim %d: DotInt8 = %d, want %d", dim, got, want)
		}
		x, y := randomBits(rng, dim/8), randomBits(rng, dim/8)
		wantH := 0
		for i := range x {
			wantH += bits.OnesCount8(x[i] ^ y[i])
		}
		if got := hamming(x, y); got != wantH {
			t.Errorf("dim %d: Hamming = %d, want %d", dim, got, wantH)
		}
	}
	all := make([]int8, 4096)
	for i := range all {
		all[i] = -128 + 1 // the quantiser never emits -128
	}
	if got := DotInt8(all, all); got != 4096*127*127 {
		t.Errorf("the largest dot product overflowed: %d", got)
	}
}

// TestShortlistIsStableAndExact compares the heap shortlist with a full
// sort, on a corpus with many tied distances, inserted in two orders.
func TestShortlistIsStableAndExact(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	const n, dim = 3000, 16 // 16 bits: distances 0..16, so ties are everywhere
	ids := rng.Perm(n)
	vecs := make([][]byte, n)
	for i := range vecs {
		vecs[i] = randomBits(rng, dim/8)
	}
	query := randomBits(rng, dim/8)

	build := func(order []int) *BitMatrix {
		m := NewBitMatrix(dim)
		for _, i := range order {
			m.Add(int64(ids[i]), vecs[i])
		}
		return m
	}
	forward := make([]int, n)
	for i := range forward {
		forward[i] = i
	}
	backward := slices.Clone(forward)
	slices.Reverse(backward)

	brute := make([]Candidate, n)
	for i := range brute {
		brute[i] = Candidate{ID: int64(ids[i]), Distance: hamming(query, vecs[i])}
	}
	sort.Slice(brute, func(i, j int) bool { return worse(brute[j], brute[i]) })

	for _, k := range []int{1, 10, 200, n, n + 5} {
		a := build(forward).Shortlist(query, k)
		b := build(backward).Shortlist(query, k)
		want := brute[:min(k, n)]
		if !slices.Equal(a, want) || !slices.Equal(b, want) {
			t.Fatalf("k=%d: shortlist differs from the full sort or between insertion orders", k)
		}
	}
	if got := build(forward).Shortlist(query, 0); got != nil {
		t.Errorf("k=0 gave %v", got)
	}
	if got := NewBitMatrix(dim).Shortlist(query, 5); got != nil {
		t.Errorf("an empty matrix gave %v", got)
	}
}

func BenchmarkEmbedSymbol(b *testing.B) {
	texts := []string{
		"handle callback server handle callback func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) error",
		"capture payment payment service capture payment(ctx context.Context, amount int64) (Receipt, error) Captures an authorised payment.",
		"get user name user repo get user name(id string) string",
	}
	run := func(b *testing.B, m *Model) {
		b.ReportAllocs()
		for i := 0; b.Loop(); i++ {
			_ = m.Embed(texts[i%len(texts)])
		}
	}
	b.Run("tiny", func(b *testing.B) { run(b, loadTiny(b)) })
	if path := os.Getenv("GRAPHLUME_SEMANTIC_MODEL"); path != "" {
		m, err := Load(path, Expect{})
		if err != nil {
			b.Fatal(err)
		}
		b.Run(m.ModelID(), func(b *testing.B) { run(b, m) })
	}
}

func BenchmarkShortlist(b *testing.B) {
	const n, dim, k = 100_000, 256, 200
	rng := rand.New(rand.NewSource(11))
	m := NewBitMatrix(dim)
	for i := 0; i < n; i++ {
		m.Add(int64(i), randomBits(rng, dim/8))
	}
	query := randomBits(rng, dim/8)
	b.ReportAllocs()
	for b.Loop() {
		if got := m.Shortlist(query, k); len(got) != k {
			b.Fatal(len(got))
		}
	}
}

func BenchmarkRerankInt8(b *testing.B) {
	const n, dim = 200, 256
	rng := rand.New(rand.NewSource(13))
	q := make([]int8, dim)
	corpus := make([][]int8, n)
	for i := range corpus {
		corpus[i] = make([]int8, dim)
		for j := range corpus[i] {
			corpus[i][j] = int8(rng.Intn(255) - 127) // #nosec G115 -- in range
		}
	}
	for j := range q {
		q[j] = int8(rng.Intn(255) - 127) // #nosec G115 -- in range
	}
	b.ReportAllocs()
	for b.Loop() {
		var best int32
		for _, v := range corpus {
			best = max(best, DotInt8(q, v))
		}
		_ = best
	}
}

// hamming is the number of differing bits between two sign-bit vectors of
// equal length, computed directly: the oracle the shortlist's word-wise scan
// is checked against.
func hamming(a, b []byte) int {
	if len(a) != len(b) {
		panic("semantic: hamming of vectors of different length")
	}
	d := 0
	i := 0
	for ; i+8 <= len(a); i += 8 {
		d += bits.OnesCount64(binary.LittleEndian.Uint64(a[i:]) ^ binary.LittleEndian.Uint64(b[i:]))
	}
	for ; i < len(a); i++ {
		d += bits.OnesCount8(a[i] ^ b[i])
	}
	return d
}

// TestShortlistRefusesALongerQuery: a query with more sign bits than a row
// holds (a model of another dimension than the corpus) has no meaningful
// distance to any row. It returns no candidates instead of panicking.
func TestShortlistRefusesALongerQuery(t *testing.T) {
	t.Parallel()
	m := NewBitMatrix(64)
	m.Add(1, make([]byte, 8))
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Shortlist panicked on a longer query: %v", r)
		}
	}()
	if got := m.Shortlist(make([]byte, 9), 5); got != nil {
		t.Errorf("Shortlist of a longer query = %v, want nil", got)
	}
	if got := m.Shortlist(make([]byte, 8), 5); len(got) != 1 {
		t.Errorf("Shortlist of a full-length query = %v, want one candidate", got)
	}
}

// TestNegativeDimensionIsAnEmptyRow: a negative dimension gave a negative
// row width, so adding even an empty vector panicked with "longer than the
// matrix row". A matrix of no dimension holds vectors of no bits.
func TestNegativeDimensionIsAnEmptyRow(t *testing.T) {
	t.Parallel()
	m := NewBitMatrix(-200)
	if m.Words != 0 {
		t.Fatalf("NewBitMatrix(-200) has %d words, want 0", m.Words)
	}
	m.Add(7, nil)
	if got := m.Shortlist(nil, 1); len(got) != 1 || got[0] != (Candidate{ID: 7}) {
		t.Errorf("Shortlist = %v, want the one empty vector", got)
	}
}
