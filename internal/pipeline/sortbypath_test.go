package pipeline

import (
	"fmt"
	"testing"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
)

func TestSortByPath(t *testing.T) {
	ds := []fs.Discovered{{Path: "b.go"}, {Path: "a/c.go"}, {Path: "a.go"}, {Path: "B.go"}}
	sortByPath(ds)
	want := []string{"B.go", "a.go", "a/c.go", "b.go"}
	for i, d := range ds {
		if d.Path != want[i] {
			t.Fatalf("order = %v, want %v", ds, want)
		}
	}
	sortByPath(ds) // already sorted: unchanged
	for i, d := range ds {
		if d.Path != want[i] {
			t.Fatalf("a sorted list changed: %v", ds)
		}
	}
}

func BenchmarkSortByPathSorted(b *testing.B) {
	ds := make([]fs.Discovered, 200_000)
	for i := range ds {
		ds[i].Path = fmt.Sprintf("pkg%04d/file%06d.go", i/100, i)
	}
	b.ResetTimer()
	for b.Loop() {
		sortByPath(ds)
	}
}
