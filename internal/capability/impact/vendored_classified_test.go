package impact

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// vendoredReg serves a fixed symbol index; the other registry calls are not
// used by seedsFromChanges.
type vendoredReg struct {
	capability.Registry
	byName map[string][]registry.SymbolIndexEntry
}

func (r vendoredReg) LoadSymbolIndex(context.Context, int64) (map[string][]registry.SymbolIndexEntry, error) {
	return r.byName, nil
}

// TestVendoredClassified: a changed vendored file is indexed but is not an
// impact target, so it seeds no blast radius and is not reported unindexed.
func TestVendoredClassified(t *testing.T) {
	entries := []registry.SymbolIndexEntry{
		{ID: 1, Name: "Parse", FQN: "third_party/x.Parse", Kind: "function", FilePath: "third_party/x/a.go"},
		{ID: 2, Name: "Charge", FQN: "pay.Charge", Kind: "function", FilePath: "pay/a.go"},
		{ID: 3, Name: "Dial", FQN: "external.Dial", Kind: "function", FilePath: "pkg/external/client.go"},
	}
	byName := map[string][]registry.SymbolIndexEntry{"Parse": {entries[0]}, "Charge": {entries[1]}, "Dial": {entries[2]}}
	deps := capability.NewDeps(vendoredReg{byName: byName}, nil)
	deps.Graph = struct{ capability.Graph }{}
	idx, err := deps.SymbolIndex(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	changes := []git.Change{
		{Path: "third_party/x/a.go", Kind: git.ChangeModified},
		{Path: "pay/a.go", Kind: git.ChangeModified},
		{Path: "pkg/external/client.go", Kind: git.ChangeModified},
	}
	seeds, unindexed, vendored := seedsFromChanges(idx, changes)
	if len(seeds) != 2 || seeds[0].ID != 2 || seeds[1].ID != 3 {
		t.Fatalf("seeds = %+v; the first-party symbols (pkg/external is first-party) are the impact targets", seeds)
	}
	if len(vendored) != 1 || vendored[0] != "third_party/x/a.go" {
		t.Fatalf("vendored = %v; a vendored change is named, not dropped", vendored)
	}
	if len(unindexed) != 0 {
		t.Fatalf("unindexed = %v; a vendored file is indexed and must not be reported unindexed", unindexed)
	}
}
