package semantic

import (
	"math/bits"
	"slices"
	"sort"
	"testing"
)

// FuzzShortlist builds a BitMatrix of arbitrary dimension from arbitrary
// rows and compares Shortlist with a brute-force ranking: the same
// candidates, nearest first, ties by ascending id, k of them or all when
// fewer; nil for a query longer than a row; and the same answer whatever
// order the rows were added in.
func FuzzShortlist(f *testing.F) {
	f.Add(int16(16), int8(3), []byte{1, 2, 3, 4, 5, 6, 7, 8}, []byte{1, 2})
	f.Add(int16(0), int8(1), []byte{}, []byte{})
	f.Add(int16(65), int8(10), []byte{0xff, 0, 0xff, 0, 0xff, 0, 0xff, 0, 0xff}, []byte{0xff})
	f.Add(int16(-1), int8(1), []byte{1}, []byte{})
	f.Add(int16(-200), int8(1), []byte{}, []byte{})
	f.Add(int16(384), int8(-1), []byte{9, 9, 9}, []byte{9})
	f.Fuzz(func(t *testing.T, dim int16, k int8, data, query []byte) {
		m := NewBitMatrix(int(dim))
		if m.Words < 0 {
			t.Fatalf("NewBitMatrix(%d) has %d words", dim, m.Words)
		}
		rowBytes := (max(int(dim), 0) + 7) / 8
		type row struct {
			id   int64
			bits []byte
		}
		var rows []row
		// Rows of rowBytes bytes, then whatever is left as one shorter row,
		// which Add zero-pads.
		for i := 0; i < len(data) && len(rows) < 512; {
			n := min(max(rowBytes, 1), len(data)-i)
			if rowBytes == 0 {
				n = 0
			}
			rows = append(rows, row{id: int64(len(rows)*7%13 - 5), bits: data[i : i+n]})
			if n == 0 {
				break
			}
			i += n
		}
		for _, r := range rows {
			m.Add(r.id, r.bits)
		}
		if m.Len() != len(rows) {
			t.Fatalf("Len = %d after %d adds", m.Len(), len(rows))
		}
		got := m.Shortlist(query, int(k))
		if int(k) <= 0 || len(rows) == 0 || len(query) > 8*m.Words {
			if got != nil {
				t.Fatalf("Shortlist(k=%d, %d-byte query over %d words) = %v, want nil", k, len(query), m.Words, got)
			}
			return
		}

		pad := func(b []byte) []byte { return append(slices.Clone(b), make([]byte, 8*m.Words-len(b))...) }
		q := pad(query)
		want := make([]Candidate, 0, len(rows))
		for _, r := range rows {
			d := 0
			for i, b := range pad(r.bits) {
				d += bits.OnesCount8(b ^ q[i])
			}
			want = append(want, Candidate{ID: r.id, Distance: d})
		}
		sort.SliceStable(want, func(i, j int) bool { return worse(want[j], want[i]) })
		want = want[:min(int(k), len(want))]
		if !slices.Equal(got, want) {
			t.Fatalf("Shortlist = %v, brute force %v", got, want)
		}

		r := NewBitMatrix(int(dim))
		for i := len(rows) - 1; i >= 0; i-- {
			r.Add(rows[i].id, rows[i].bits)
		}
		if again := r.Shortlist(query, int(k)); !slices.Equal(again, got) {
			t.Fatalf("insertion order changed the shortlist: %v then %v", got, again)
		}
	})
}
