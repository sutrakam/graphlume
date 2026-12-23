package registry

import (
	"context"
	"fmt"
	"testing"
)

// TestCandidatesAreInPathOrderAndTheCapKeepsTheFirstByPath: a name with 30
// definitions, cut at 10. The list is in path order, and the ten kept are
// the first ten by path, not the ten lowest ids: an incremental index gives
// the files it re-indexes the highest ids, and their definitions fell out of
// the cut that a fresh index of the same tree kept them in.
func TestCandidatesAreInPathOrderAndTheCapKeepsTheFirstByPath(t *testing.T) {
	ctx := context.Background()
	r, run := seedDefinitions(t, "IDisposable", 30)
	got, err := NewCandidateCache(r, run, 0, 10).Candidates(ctx, []string{"IDisposable"})
	if err != nil {
		t.Fatal(err)
	}
	// pkg1, pkg10 ... pkg18: lexical order of the paths.
	want := "[pkg1/types.ts pkg10/types.ts pkg11/types.ts pkg12/types.ts pkg13/types.ts " +
		"pkg14/types.ts pkg15/types.ts pkg16/types.ts pkg17/types.ts pkg18/types.ts]"
	var paths []string
	for _, e := range got["IDisposable"] {
		paths = append(paths, e.FilePath)
	}
	if fmt.Sprint(paths) != want {
		t.Errorf("candidates %v, want %s", paths, want)
	}
	if e := got["IDisposable"][1]; e.Line != 10 {
		t.Errorf("the entry does not carry its line: %+v", e)
	}
}

// TestCandidateBefore is path, then line, then column, then id.
func TestCandidateBefore(t *testing.T) {
	e := func(id int64, path string, line, col int) SymbolIndexEntry {
		return SymbolIndexEntry{ID: id, FilePath: path, Line: line, Col: col}
	}
	for _, tc := range []struct {
		a, b SymbolIndexEntry
	}{
		{e(9, "a.go", 50, 9), e(1, "b.go", 1, 0)},
		{e(9, "a.go", 3, 9), e(1, "a.go", 7, 0)},
		{e(9, "a.go", 3, 2), e(1, "a.go", 3, 8)},
		{e(1, "a.go", 3, 2), e(9, "a.go", 3, 2)},
	} {
		if !CandidateBefore(tc.a, tc.b) || CandidateBefore(tc.b, tc.a) {
			t.Errorf("CandidateBefore(%+v, %+v) is not the order", tc.a, tc.b)
		}
	}
}
