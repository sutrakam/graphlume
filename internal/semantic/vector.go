package semantic

import (
	"encoding/binary"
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

// Hamming is the number of differing bits between two sign-bit vectors of
// equal length.
func Hamming(a, b []byte) int {
	if len(a) != len(b) {
		panic("semantic: Hamming of vectors of different length")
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

// BitMatrix holds the sign-bit vectors of a corpus contiguously, one row of
// Words uint64 per vector, for a cache-friendly Hamming scan.
type BitMatrix struct {
	Words int
	data  []uint64
	ids   []int64
}

// NewBitMatrix returns an empty matrix for vectors of dim components.
func NewBitMatrix(dim int) *BitMatrix {
	return &BitMatrix{Words: (dim + 63) / 64}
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

// Candidate is one shortlist entry.
type Candidate struct {
	ID       int64
	Distance int
}

// Shortlist returns the k vectors nearest to query by Hamming distance,
// nearest first, ties broken by ascending id, so the result does not depend
// on insertion order.
func (m *BitMatrix) Shortlist(query []byte, k int) []Candidate {
	if k <= 0 || len(m.ids) == 0 {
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
