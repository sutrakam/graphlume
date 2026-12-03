package registry

import "testing"

func TestLineMapPrefixAndSuffix(t *testing.T) {
	old := "a\nb\nc\nd\ne\n"
	cur := "a\nb\nX\nY\nd\ne\n" // c became X and Y
	m := NewLineMap(old, cur)
	for _, tc := range []struct{ old, want int }{
		{1, 1}, {2, 2}, // prefix
		{3, -1},        // changed
		{4, 5}, {5, 6}, // suffix, shifted by one
		{0, -1}, {9, -1},
	} {
		if got := m.Map(tc.old); got != tc.want {
			t.Errorf("Map(%d) = %d, want %d", tc.old, got, tc.want)
		}
	}
}

func TestLineMapIdenticalAndEmpty(t *testing.T) {
	if got := NewLineMap("a\nb\n", "a\nb\n").Map(2); got != 2 {
		t.Errorf("identical: Map(2) = %d, want 2", got)
	}
	if got := NewLineMap("", "a\n").Map(1); got != -1 {
		t.Errorf("from empty: Map(1) = %d, want -1", got)
	}
}
