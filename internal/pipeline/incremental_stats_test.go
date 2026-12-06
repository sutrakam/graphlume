package pipeline

import (
	"reflect"
	"testing"
)

// A run drained in slices reports what all its slices did, every counter.
func TestIncrementalStatsAddSumsEveryCounter(t *testing.T) {
	a := IncrementalStats{DefinitionsBackfilled: 1, ScopedBinders: 2, ScopedClientCalls: 3, GoTypesFiles: 4, DurableFiles: 5, ReResolvedPaths: []string{"b.go"}}
	b := IncrementalStats{DefinitionsBackfilled: 10, ScopedBinders: 20, ScopedClientCalls: 30, GoTypesFiles: 40, DurableFiles: 50, ReResolvedPaths: []string{"a.go", "b.go"}}
	a.add(b)
	want := IncrementalStats{DefinitionsBackfilled: 11, ScopedBinders: 22, ScopedClientCalls: 33, GoTypesFiles: 44, DurableFiles: 55, ReResolvedPaths: []string{"a.go", "b.go"}}
	if !reflect.DeepEqual(a, want) {
		t.Fatalf("add = %+v\nwant  %+v", a, want)
	}
}
