package semantic

import (
	"math/bits"
	"sort"
)

// DotInt8 is the integer dot product of two int8 vectors of equal length.
// The sum is exact (|sum| <= dim*127*127), so its value cannot depend on the
// order of accumulation or on the architecture.
func DotInt8(a, b []int8) int32 {
	if len(a) != len(b) {
		panic("semantic: DotInt8 of vectors of different length")
	}
	var s int32
	for i := range a {
		s += int32(a[i]) * int32(b[i])
	}
	return s
}

// BitMatrix holds the sign-bit vectors of a corpus contiguously, one row of
// Words uint64 per vector, for a cache-friendly Hamming scan.
type BitMatrix struct {
	Words int
	data  []uint64
	ids   []int64
}

// NewBitMatrix returns an empty matrix for vectors of dim components. A
// negative dim is read as 0: a row cannot be narrower than no bits.
func NewBitMatrix(dim int) *BitMatrix {
	return &BitMatrix{Words: (max(dim, 0) + 63) / 64}
}

// Add appends the sign bits of one vector with its caller-chosen id (a
// symbol id), which breaks ties in Shortlist.
func (m *BitMatrix) Add(id int64, signBits []byte) {
	if len(signBits) > 8*m.Words {
		panic("semantic: sign-bit vector longer than the matrix row")
	}
	row := make([]uint64, m.Words)
	for i, b := range signBits {
		row[i/8] |= uint64(b) << (8 * (i % 8))
	}
	m.data = append(m.data, row...)
	m.ids = append(m.ids, id)
}

// Len is the number of vectors held.
func (m *BitMatrix) Len() int { return len(m.ids) }

// ID is the id of row i.
func (m *BitMatrix) ID(i int) int64 { return m.ids[i] }

// Row is the packed sign bits of row i, Words words. The caller must not
// modify it.
func (m *BitMatrix) Row(i int) []uint64 { return m.data[i*m.Words : (i+1)*m.Words : (i+1)*m.Words] }

// AddRow appends a row already packed as Row returns it, so a matrix can be
// built from another's rows without unpacking them.
func (m *BitMatrix) AddRow(id int64, row []uint64) {
	if len(row) != m.Words {
		panic("semantic: packed row of another width than the matrix")
	}
	m.data = append(m.data, row...)
	m.ids = append(m.ids, id)
}

// Candidate is one shortlist entry.
type Candidate struct {
	ID       int64
	Distance int
}

// Shortlist returns the k vectors nearest to query by Hamming distance,
// nearest first, ties broken by ascending id, so the result does not depend
// on insertion order.
//
// A query with more sign bits than a row holds comes from a model of another
// dimension than the corpus; it is near nothing, and Shortlist returns nil
// rather than panic in a serving path. A shorter query is zero-padded, as Add
// pads a shorter row.
func (m *BitMatrix) Shortlist(query []byte, k int) []Candidate {
	if k <= 0 || len(m.ids) == 0 || len(query) > 8*m.Words {
		return nil
	}
	q := make([]uint64, m.Words)
	for i, b := range query {
		q[i/8] |= uint64(b) << (8 * (i % 8))
	}
	// A bounded max-heap of the best k seen so far: its root is the worst
	// kept candidate, so most rows are rejected after one comparison.
	h := make(candHeap, 0, min(k, len(m.ids)))
	for r, id := range m.ids {
		row := m.data[r*m.Words : (r+1)*m.Words]
		d := 0
		for w, x := range row {
			d += bits.OnesCount64(x ^ q[w])
		}
		c := Candidate{ID: id, Distance: d}
		if len(h) < k {
			h.push(c)
		} else if worse(h[0], c) {
			h[0] = c
			h.down(0)
		}
	}
	out := []Candidate(h)
	sort.Slice(out, func(i, j int) bool { return worse(out[j], out[i]) })
	return out
}

// worse reports whether a ranks after b: farther, or as far with a larger id.
func worse(a, b Candidate) bool {
	if a.Distance != b.Distance {
		return a.Distance > b.Distance
	}
	return a.ID > b.ID
}

// candHeap is a max-heap under worse: the root is the worst candidate.
type candHeap []Candidate

func (h *candHeap) push(c Candidate) {
	*h = append(*h, c)
	i := len(*h) - 1
	for i > 0 {
		p := (i - 1) / 2
		if !worse((*h)[i], (*h)[p]) {
			break
		}
		(*h)[i], (*h)[p] = (*h)[p], (*h)[i]
		i = p
	}
}

func (h candHeap) down(i int) {
	for {
		l := 2*i + 1
		if l >= len(h) {
			return
		}
		big := l
		if r := l + 1; r < len(h) && worse(h[r], h[l]) {
			big = r
		}
		if !worse(h[big], h[i]) {
			return
		}
		h[i], h[big] = h[big], h[i]
		i = big
	}
}
