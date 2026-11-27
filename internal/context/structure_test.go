package context

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
)

// legacyTree is the semantic fixture plus a definition deprecated by an
// explicit marker. Nothing calls it, and no name in it shares a word with
// semanticTask.
var legacyTree = map[string]string{
	"legacy/legacy.go": `package legacy

// Book stores an amount.
//
// Deprecated: use ledger.Record.
func Book(amount int) {}
`,
}

func structureFixture(t *testing.T) (*registry.Registry, *graph.Graph, int64) {
	t.Helper()
	root := t.TempDir()
	for _, tree := range []map[string]string{semanticTree, legacyTree} {
		for p, body := range tree {
			full := filepath.Join(root, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return indexFixture(t, root)
}

// seededBy assembles semanticTask with the named semantic hits in rank
// order, the definitions named in diff as the working diff, room for one
// semantic seed and each hit admitted on its rank alone, so the structural
// multiplier alone decides which one takes the seed. It returns that seed's
// name.
func seededBy(t *testing.T, diff []string, names ...string) string {
	t.Helper()
	reg, g, run := structureFixture(t)
	ids := make([]int64, len(names))
	for i, n := range names {
		ids[i] = symbolID(t, reg, run, n)
	}
	var near []int64
	for _, n := range diff {
		near = append(near, symbolID(t, reg, run, n))
	}
	tun := DefaultTuning()
	tun.SemanticSeeds = 1
	tun.SemanticSoloRank = len(names)
	req := Request{Task: semanticTask, Tuning: &tun, Semantic: fakeSemantic{ids: ids}, WorkingDiff: near}
	pack, err := NewAssembler().Assemble(context.Background(), reg, g, run, req)
	if err != nil {
		t.Fatal(err)
	}
	seeded := ""
	for _, it := range pack.Items {
		if it.DiscoveryMode == DiscoveryModeSemanticSeed {
			if seeded != "" {
				t.Fatalf("two semantic seeds (%s, %s) with room for one", seeded, it.Name)
			}
			seeded = it.Name
		}
	}
	return seeded
}

// TestSemanticSeedsBoostTheWorkingDiff: of two hits, the second-ranked one
// takes the only seed once the working-tree diff names it.
func TestSemanticSeedsBoostTheWorkingDiff(t *testing.T) {
	if got := seededBy(t, nil, "Record", "RenderBanner"); got != "Record" {
		t.Fatalf("with no diff the seed is %q, want Record", got)
	}
	if got := seededBy(t, []string{"RenderBanner"}, "Record", "RenderBanner"); got != "RenderBanner" {
		t.Fatalf("with RenderBanner in the working diff the seed is %q, want RenderBanner", got)
	}
}

// TestSemanticSeedsBoostAUsedExport: Record is exported and CapturePayment
// calls it; RenderBanner is exported and nothing calls it. The called one
// outranks the better semantic hit, and the uncalled one is not penalised
// for it (TestSemanticSeedsNeverPenaliseNoCallers).
func TestSemanticSeedsBoostAUsedExport(t *testing.T) {
	if got := seededBy(t, nil, "RenderBanner", "Record"); got != "Record" {
		t.Fatalf("the seed is %q, want Record: an exported definition something calls", got)
	}
}

// TestSemanticSeedsPenaliseAnExplicitDeprecation: Book carries a
// "Deprecated:" paragraph, so the second-ranked hit takes the seed.
func TestSemanticSeedsPenaliseAnExplicitDeprecation(t *testing.T) {
	if got := seededBy(t, nil, "Book", "RenderBanner"); got != "RenderBanner" {
		t.Fatalf("the seed is %q, want RenderBanner over the deprecated Book", got)
	}
}

// TestSemanticSeedsNeverPenaliseNoCallers: nothing calls RenderBanner, and
// its facts say only that it is exported, so its multiplier is the neutral
// 1000: an empty caller list means unresolved, not absent.
func TestSemanticSeedsNeverPenaliseNoCallers(t *testing.T) {
	reg, _, run := structureFixture(t)
	banner := symbolID(t, reg, run, "RenderBanner")
	cat, err := (&catalogueCache{}).get(context.Background(), reg, run)
	if err != nil {
		t.Fatal(err)
	}
	st, note := symbolStructures(context.Background(), reg, run, cat, []int64{banner}, nil)
	if note != "" {
		t.Fatalf("the facts were not read: %s", note)
	}
	want := search.Structure{Exported: true}
	if st[banner] != want || search.StructuralMultiplier(st[banner]) != search.PerMille {
		t.Fatalf("RenderBanner's facts are %+v, want %+v and the neutral multiplier", st[banner], want)
	}
}

// TestExpansionSeedsBoostTheWorkingDiff: two files hold both expand terms
// and nothing of the task's words, with room for one expansion seed. Whichever
// one ranks second takes the seed once the working diff names a definition
// in it.
func TestExpansionSeedsBoostTheWorkingDiff(t *testing.T) {
	root := t.TempDir()
	for p, body := range map[string]string{
		"north/north.go": "package north\n\n// SettleNorth settles with the processor.\nfunc SettleNorth() {}\n",
		"south/south.go": "package south\n\n// SettleSouth settles with the processor.\nfunc SettleSouth() {}\n",
		"go.mod":         "module example.com/shop\n\ngo 1.22\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reg, _, run := indexFixture(t, root)
	ctx := context.Background()
	cat, err := (&catalogueCache{}).get(ctx, reg, run)
	if err != nil {
		t.Fatal(err)
	}
	th := DefaultTuning().Thresholds
	th.ExpansionSeeds = 1
	intent := ParseTask(expansionTask)
	terms, _ := parseExpand(expansionTask, expansionTerms)
	lexical, err := searchLexical(ctx, reg, intent, th)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := expansionHits(ctx, reg, terms, th)
	if err != nil || len(hits) != 2 {
		t.Fatalf("expansion hits %v, %v; the fixture needs both files", hits, err)
	}
	seeded := func(diff []int64) string {
		t.Helper()
		_, nearFiles := nearSet(cat, diff)
		seeds := addExpansionSeeds(cat, expansionTask, intent, terms, nil, lexical, hits, nearFiles, th)
		if len(seeds) != 1 {
			t.Fatalf("%d expansion seeds with room for one", len(seeds))
		}
		return cat.symbols[seeds[0].symbolID].Name
	}
	first := seeded(nil)
	second := map[string]string{"SettleNorth": "SettleSouth", "SettleSouth": "SettleNorth"}[first]
	if second == "" {
		t.Fatalf("with no diff the expansion seed is %q, want one of the two files", first)
	}
	if got := seeded([]int64{symbolID(t, reg, run, second)}); got != second {
		t.Fatalf("with %s in the working diff the seed is %q, want %s", second, got, second)
	}
}
