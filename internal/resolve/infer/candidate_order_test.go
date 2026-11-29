package infer

import (
	"sort"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// byIDOrder is the order the registry used to hand candidates over in, which
// an incremental index changes: a re-indexed file's definitions get the
// highest ids.
func byIDOrder(entries ...registry.SymbolIndexEntry) map[string][]registry.SymbolIndexEntry {
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	return index(entries...)
}

// TestDeclaredBeforeIsPathThenPosition: the first of several declarations is
// the first by path and then by line and column, whatever their ids. Within a
// file the ids used to decide, and an incremental index renumbers a file it
// re-indexes.
func TestDeclaredBeforeIsPathThenPosition(t *testing.T) {
	at := func(id int64, file string, line, col int) registry.SymbolIndexEntry {
		e := def(id, "function", file, "f", 1)
		e.Line, e.Col = line, col
		return e
	}
	for _, tc := range []struct {
		name  string
		a, b  registry.SymbolIndexEntry
		aWins bool
	}{
		{"path first", at(9, "a.go", 50, 0), at(1, "b.go", 1, 0), true},
		{"then line", at(9, "a.go", 3, 0), at(1, "a.go", 7, 0), true},
		{"then column", at(9, "a.go", 3, 2), at(1, "a.go", 3, 8), true},
		{"id last", at(1, "a.go", 3, 2), at(9, "a.go", 3, 2), true},
	} {
		if got := declaredBefore(tc.a, tc.b); got != tc.aWins {
			t.Errorf("%s: declaredBefore = %v", tc.name, got)
		}
		if got := earliest([]registry.SymbolIndexEntry{tc.b, tc.a}); got.ID != tc.a.ID {
			t.Errorf("%s: earliest = %d, want %d", tc.name, got.ID, tc.a.ID)
		}
	}
}

// TestMergeByIDKeepsCandidateOrder: a candidate list widened by the guided
// lookup stays in candidate order (path, position), not id order.
func TestMergeByIDKeepsCandidateOrder(t *testing.T) {
	a := def(9, "function", "a/x.go", "f", 1)
	b := def(1, "function", "b/x.go", "f", 2)
	c := def(5, "function", "c/x.go", "f", 3)
	got := mergeByID([]registry.SymbolIndexEntry{a, c}, []registry.SymbolIndexEntry{b, a})
	if len(got) != 3 || got[0].ID != 9 || got[1].ID != 1 || got[2].ID != 5 {
		t.Errorf("merged = %v %v %v, want a/, b/, c/", got[0].FilePath, got[1].FilePath, got[2].FilePath)
	}
}

// TestCallInObjectChoosesTheObjectByPath: a Scala directory declares the
// object `read` in two files, each with a `bytes`. `read.bytes(p)` binds into
// the first object by path, whichever file the index numbered first.
func TestCallInObjectChoosesTheObjectByPath(t *testing.T) {
	for _, laterFirst := range []bool{false, true} {
		a, b := int64(1), int64(3)
		if laterFirst {
			a, b = 3, 1
		}
		idx := byIDOrder(
			def(a, "variable", "src/ReadA.scala", "read", 10+a),
			def(a+1, "function", "src/ReadA.scala", "read.bytes", 10+a),
			def(b, "variable", "src/ReadB.scala", "read", 10+b),
			def(b+1, "function", "src/ReadB.scala", "read.bytes", 10+b),
		)
		r := New(idx, Options{})
		edges, _, _ := resolveOne(t, r, registry.FileRefs{
			FileID: 20, Path: "src/Main.scala", Language: "scala",
			Symbols: within(99, "src/Main.scala", "Main"),
			Refs:    []registry.Reference{callRef(1, "bytes", model.ReceiverName, "read", 5)},
		})
		got := edgesByLine(edges)
		if got[5].dst != a+1 {
			t.Errorf("ReadB numbered first = %v: read.bytes() bound to %d, want ReadA.scala's bytes (%d): %+v",
				laterFirst, got[5].dst, a+1, edges)
		}
	}
}
