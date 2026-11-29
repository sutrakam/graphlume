package infer

import (
	"context"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// BenchmarkResolveFileMemberCalls resolves calls made on a receiver of no
// known type (`obj.mN()`), each name declared as a method by eight types:
// the candidate filter in ResolveFile and memberByName both run for every
// reference. Its allocs/op is the figure for their scratch slices.
func BenchmarkResolveFileMemberCalls(b *testing.B) {
	var entries []registry.SymbolIndexEntry
	id := int64(1)
	for n := 0; n < 50; n++ {
		for t := 0; t < 8; t++ {
			file := fmt.Sprintf("pkg%d/t%d.go", t, t)
			entries = append(entries, sym(id, fmt.Sprintf("m%d", n), fmt.Sprintf("%s:T%d.m%d", file, t, n), file, int64(t+10), true))
			id++
		}
	}
	idx := index(entries...)
	r := New(idx, Options{})

	refs := make([]registry.Reference, 500)
	for i := range refs {
		refs[i] = registry.Reference{
			ID: int64(i), Name: fmt.Sprintf("m%d", i%50), Receiver: "obj",
			Kind: "reference.call", Line: i%900 + 1,
		}
	}
	fr := registry.FileRefs{FileID: 1, Path: "main/a.go", Symbols: enclose(1, "C"), Refs: refs}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var st Stats
		if _, _, err := r.ResolveFile(context.Background(), fr, &st); err != nil {
			b.Fatal(err)
		}
	}
}
