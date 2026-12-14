package mcp

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// nearNames is the names of a working diff's definitions, sorted.
func nearNames(t *testing.T, srv *Server, runID int64, near workingDiff) []string {
	t.Helper()
	syms, err := srv.deps.Registry.SymbolsByIDs(context.Background(), runID, near.symbols)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range syms {
		out = append(out, s.Name)
	}
	sort.Strings(out)
	return out
}

// TestWorkingDiffBoostUsesHandoffMapping: the working diff fusion weighs is
// the handoff tool's mapping of the diff onto indexed definitions, plus one
// resolved CALLS edge either way, and a file holding any of it outranks a
// better bm25 match.
func TestWorkingDiffBoostUsesHandoffMapping(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	ctx := context.Background()
	runID, _, err := srv.currentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}

	// middle (svc/flow.go:20-30) is edited; entry calls it and it calls
	// leaf. orphanHelper and PublicUnused are neither changed nor one call
	// away.
	near := srv.workingDiffWith(ctx, runID, fakeGit(refs, editMiddle, nil))
	if got, want := nearNames(t, srv, runID, near), []string{"entry", "leaf", "middle"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("working diff = %v, want %v", got, want)
	}
	if !near.files["svc/flow.go"] || !near.files["svc/store.go"] || len(near.files) != 2 {
		t.Fatalf("working diff files = %v, want svc/flow.go and svc/store.go", near.files)
	}

	// The same diff of the same index is answered from memory: the base's
	// content, which mapping needs, is not read again.
	unread := fakeGit(refs, editMiddle, nil)
	unread.baseHashes = func(context.Context, string, string, []string) (map[string][]string, error) {
		return nil, errors.New("the base was read again")
	}
	if again := srv.workingDiffWith(ctx, runID, unread); !reflect.DeepEqual(again, near) {
		t.Fatalf("a second read of the same diff gave %+v, want %+v", again, near)
	}

	// bm25 ranks other/a.go first; svc/store.go holds leaf, one call from
	// the edit, and takes first place once the diff is weighed.
	lexical := []registry.FileMatch{{Path: "other/a.go"}, {Path: "svc/store.go"}}
	plain := fileLists{query: "store", lexical: lexical}.fuse()
	if plain[0].Path != "other/a.go" {
		t.Fatalf("with no diff the first file is %s, want other/a.go", plain[0].Path)
	}
	boosted := fileLists{query: "store", lexical: lexical, near: near.files}.fuse()
	if boosted[0].Path != "svc/store.go" {
		t.Fatalf("with the diff the first file is %s, want svc/store.go", boosted[0].Path)
	}

	// An index whose revision this repository no longer has cannot be
	// mapped, so nothing is boosted, and a clean tree has nothing to boost.
	gone := srv.workingDiffWith(ctx, runID, fakeGit(map[string]string{"HEAD": builtSHA}, editMiddle, nil))
	clean := srv.workingDiffWith(ctx, runID, fakeGit(refs, "", nil))
	if len(gone.symbols) != 0 || len(gone.files) != 0 || len(clean.symbols) != 0 || len(clean.files) != 0 {
		t.Fatalf("an unmappable or empty diff boosted %+v / %+v", gone, clean)
	}
}
