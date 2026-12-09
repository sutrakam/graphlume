package parse

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// goSource is a small Go file with n functions, one per three lines.
func goSource(n int) []byte {
	var b strings.Builder
	b.WriteString("package demo\n\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "func Fn%04d(a int) int {\n\treturn a + %d\n}\n", i, i)
	}
	return []byte(b.String())
}

// splice replaces src[start:oldEnd] with ins and returns the edit that says so.
func splice(src []byte, start, oldEnd int, ins string) ([]byte, ByteEdit) {
	out := make([]byte, 0, len(src)-(oldEnd-start)+len(ins))
	out = append(out, src[:start]...)
	out = append(out, ins...)
	out = append(out, src[oldEnd:]...)
	return out, ByteEdit{Start: start, OldEnd: oldEnd, NewEnd: start + len(ins)}
}

// freshSymbols is what a tree parsed from nothing reads in src.
func freshSymbols(t *testing.T, path string, src []byte) []TaggedSymbol {
	t.Helper()
	o := NewOpenTrees(NewRegistry(), 0)
	syms, err := o.Open(context.Background(), path, src)
	if err != nil {
		t.Fatalf("fresh open: %v", err)
	}
	return syms
}

func taggedNames(syms []TaggedSymbol) []string {
	out := make([]string, 0, len(syms))
	for _, s := range syms {
		out = append(out, s.Name)
	}
	return out
}

func TestIncrementalReparseMatchesFull(t *testing.T) {
	ctx := context.Background()
	const path = "demo/edit.go"
	src := goSource(40)
	o := NewOpenTrees(NewRegistry(), 0)
	if _, err := o.Open(ctx, path, src); err != nil {
		t.Fatalf("open: %v", err)
	}

	// Three edits in a row, each applied to the tree the last one left:
	// a rename, an inserted function, and a deleted one.
	rename := bytes.Index(src, []byte("Fn0007"))
	steps := []func([]byte) ([]byte, ByteEdit){
		func(s []byte) ([]byte, ByteEdit) { return splice(s, rename, rename+6, "Renamed") },
		func(s []byte) ([]byte, ByteEdit) {
			inserted := bytes.Index(s, []byte("func Fn0020"))
			return splice(s, inserted+1, inserted+1, "unc Added(x string) string {\n\treturn x\n}\n\nf")
		},
		func(s []byte) ([]byte, ByteEdit) {
			i := bytes.Index(s, []byte("func Fn0030"))
			j := bytes.Index(s, []byte("func Fn0031"))
			return splice(s, i, j, "")
		},
	}
	for n, step := range steps {
		next, edit := step(src)
		got, incremental, err := o.Edit(ctx, path, edit, next)
		if err != nil {
			t.Fatalf("edit %d: %v", n, err)
		}
		if !incremental {
			t.Fatalf("edit %d: a clean byte-range edit on an open file was not reparsed incrementally", n)
		}
		want := freshSymbols(t, path, next)
		if len(want) == 0 {
			t.Fatalf("edit %d: fresh parse found no symbols", n)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("edit %d: incremental symbols differ from a fresh parse\n got: %v\nwant: %v", n, taggedNames(got), taggedNames(want))
		}
		src = next
	}
	names := taggedNames(freshSymbols(t, path, src))
	for _, must := range []string{"Renamed", "Added"} {
		if !slices.Contains(names, must) {
			t.Fatalf("symbol %q missing after the edits: %v", must, names)
		}
	}
	if slices.Contains(names, "Fn0030") {
		t.Fatalf("deleted function Fn0030 is still read: %v", names)
	}
}

func TestReparseFallbackOnBadEdit(t *testing.T) {
	ctx := context.Background()
	const path = "demo/bad.go"
	src := goSource(10)
	next, good := splice(src, bytes.Index(src, []byte("Fn0003")), bytes.Index(src, []byte("Fn0003"))+6, "Other")

	bad := map[string]ByteEdit{
		// The range says text before the change moved, which it did not.
		"start past the change": {Start: good.Start + 4, OldEnd: good.OldEnd, NewEnd: good.NewEnd},
		// The lengths do not add up to the new source.
		"length mismatch": {Start: good.Start, OldEnd: good.OldEnd, NewEnd: good.NewEnd + 3},
		"out of range":    {Start: len(src) + 10, OldEnd: len(src) + 12, NewEnd: len(src) + 11},
		"inverted":        {Start: good.OldEnd, OldEnd: good.Start, NewEnd: good.Start},
	}
	want := freshSymbols(t, path, next)
	names := make([]string, 0, len(bad))
	for name := range bad {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			o := NewOpenTrees(NewRegistry(), 0)
			if _, err := o.Open(ctx, path, src); err != nil {
				t.Fatalf("open: %v", err)
			}
			got, incremental, err := o.Edit(ctx, path, bad[name], next)
			if err != nil {
				t.Fatalf("edit: %v", err)
			}
			if incremental {
				t.Fatal("an edit that does not describe the change was applied incrementally")
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("fallback symbols differ from a fresh parse\n got: %v\nwant: %v", taggedNames(got), taggedNames(want))
			}
			// The full parse left a tree, so the next clean edit is incremental.
			again, edit := splice(next, good.Start, good.Start+5, "Third")
			if _, inc, err := o.Edit(ctx, path, edit, again); err != nil || !inc {
				t.Fatalf("edit after fallback: incremental=%v err=%v", inc, err)
			}
		})
	}

	t.Run("no tree", func(t *testing.T) {
		o := NewOpenTrees(NewRegistry(), 0)
		got, incremental, err := o.Edit(ctx, path, good, next)
		if err != nil {
			t.Fatalf("edit: %v", err)
		}
		if incremental || !reflect.DeepEqual(got, want) {
			t.Fatalf("a file with no kept tree: incremental=%v, symbols %v", incremental, taggedNames(got))
		}
	})

	t.Run("evicted past the cap", func(t *testing.T) {
		o := NewOpenTrees(NewRegistry(), 0)
		if _, err := o.Open(ctx, path, src); err != nil {
			t.Fatalf("open: %v", err)
		}
		for i := 0; i < DefaultOpenTrees; i++ {
			if _, err := o.Open(ctx, fmt.Sprintf("demo/other%02d.go", i), goSource(1)); err != nil {
				t.Fatalf("open other: %v", err)
			}
		}
		if n := o.Len(); n != DefaultOpenTrees {
			t.Fatalf("kept %d trees, cap is %d", n, DefaultOpenTrees)
		}
		_, incremental, err := o.Edit(ctx, path, good, next)
		if err != nil || incremental {
			t.Fatalf("the least recently used file should have been evicted: incremental=%v err=%v", incremental, err)
		}
	})
}

// BenchmarkEditCheckOpenFile measures one keystroke-sized edit on an open
// 5,000-line file: the incremental reparse and the symbols read from it. The
// target is a p95 under 50 ms.
func BenchmarkEditCheckOpenFile(b *testing.B) {
	ctx := context.Background()
	const path = "demo/big.go"
	src := goSource(1666) // 2 + 3*1666 = 5,000 lines
	o := NewOpenTrees(NewRegistry(), 0)
	if _, err := o.Open(ctx, path, src); err != nil {
		b.Fatalf("open: %v", err)
	}
	at := bytes.Index(src, []byte("Fn0833"))
	names := []string{"Gn0833", "Fn0833"}
	durations := make([]time.Duration, 0, b.N)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		next, edit := splice(src, at, at+6, names[i%2])
		start := time.Now()
		_, incremental, err := o.Edit(ctx, path, edit, next)
		durations = append(durations, time.Since(start))
		if err != nil || !incremental {
			b.Fatalf("edit %d: incremental=%v err=%v", i, incremental, err)
		}
		src = next
	}
	b.StopTimer()
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p95 := durations[(len(durations)*95)/100]
	if len(durations) >= 20 && p95 > 50*time.Millisecond {
		b.Errorf("p95 edit check %v, want under 50ms", p95)
	}
	b.ReportMetric(float64(p95.Microseconds())/1000, "p95-ms")
}

func TestEditBoundsGrowthAndInsertion(t *testing.T) {
	ctx := context.Background()
	const path = "demo/grow.go"
	src := goSource(10)

	t.Run("edit grows the file past the limit", func(t *testing.T) {
		limit := len(src) + 64
		o := NewOpenTrees(NewRegistry(WithMaxSourceBytes(limit)), 0)
		if _, err := o.Open(ctx, path, src); err != nil {
			t.Fatalf("open: %v", err)
		}
		block := strings.Repeat("// padding line that grows the file\n", 10)
		next, edit := splice(src, len(src), len(src), block)
		syms, incremental, err := o.Edit(ctx, path, edit, next)
		if err == nil || !strings.Contains(err.Error(), "parse limit") {
			t.Fatalf("an edit past the parse limit was read: incremental=%v syms=%d err=%v", incremental, len(syms), err)
		}
		if incremental || syms != nil {
			t.Fatalf("over-limit edit returned incremental=%v syms=%d", incremental, len(syms))
		}
		if n := o.Len(); n != 0 {
			t.Fatalf("the tree for an over-limit file is still kept: %d trees", n)
		}
	})

	t.Run("large insertion is parsed in full", func(t *testing.T) {
		o := NewOpenTrees(NewRegistry(), 0)
		if _, err := o.Open(ctx, path, src); err != nil {
			t.Fatalf("open: %v", err)
		}
		block := string(goSource(maxIncrementalInsert / 30)[len("package demo\n\n"):])
		block = strings.ReplaceAll(block, "func Fn", "func Big")
		if len(block) <= maxIncrementalInsert {
			t.Fatalf("test block is %d bytes, want over %d", len(block), maxIncrementalInsert)
		}
		next, edit := splice(src, len(src), len(src), block)
		got, incremental, err := o.Edit(ctx, path, edit, next)
		if err != nil {
			t.Fatalf("edit: %v", err)
		}
		if incremental {
			t.Fatal("a large insertion was reparsed incrementally, outside the bounded parse")
		}
		if want := freshSymbols(t, path, next); !reflect.DeepEqual(got, want) {
			t.Fatalf("symbols differ from a fresh parse: got %d want %d", len(got), len(want))
		}
		// The full parse kept a tree, so a small edit after it is incremental.
		again, small := splice(next, len(next), len(next), "\n")
		if _, inc, err := o.Edit(ctx, path, small, again); err != nil || !inc {
			t.Fatalf("edit after large insertion: incremental=%v err=%v", inc, err)
		}
	})
}
