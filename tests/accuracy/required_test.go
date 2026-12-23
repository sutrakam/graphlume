package accuracy

import (
	"context"
	"path/filepath"
	"testing"
)

// requiredEdge is one edge a corpus must produce at minTier or a stronger tier.
// Recall at any tier is not enough here: an edge the "only member of that name"
// rule finds at low is not the binding these fixtures exist to pin.
type requiredEdge struct {
	kind, from, to, minTier string
}

// requiredEdges are, per corpus directory, the shapes docs/accuracy.md says
// are bound. Constructors are INSTANTIATES (not a scored kind, so they are
// asserted here and not in truth.json); a call at module level is attributed
// to the file's synthetic caller, "(top level of <path>)".
var requiredEdges = map[string][]requiredEdge{
	"java-chains": {
		{"INSTANTIATES", "shop/Main.java:run", "shop/Repo.java:Repo", "high"},
		{"INSTANTIATES", "shop/Repo.java:locate", "shop/Order.java:Order", "high"},
		{"CALLS", "shop/Main.java:run", "shop/Repo.java:locate", "high"},
	},
	"typescript-chains": {
		{"INSTANTIATES", "main.ts:run", "repo.ts:Repo", "high"},
		{"INSTANTIATES", "repo.ts:locate", "repo.ts:Order", "high"},
		{"CALLS", "main.ts:run", "repo.ts:locate", "high"},
		{"CALLS", "main.ts:(top level of main.ts)", "main.ts:run", "high"},
	},
}

func tierRank(t string) int {
	for i, name := range Tiers {
		if name == t {
			return i
		}
	}
	return len(Tiers)
}

func TestCorporaProduceTheRequiredEdges(t *testing.T) {
	for corpus, want := range requiredEdges {
		t.Run(corpus, func(t *testing.T) {
			got, err := IndexEdges(context.Background(), filepath.Join("corpora", corpus))
			if err != nil {
				t.Fatal(err)
			}
			best := map[[3]string]string{}
			for _, e := range got {
				k := [3]string{e.Kind, e.From, e.To}
				if cur, ok := best[k]; !ok || tierRank(e.Confidence) < tierRank(cur) {
					best[k] = e.Confidence
				}
			}
			for _, w := range want {
				tier, ok := best[[3]string{w.kind, w.from, w.to}]
				switch {
				case !ok:
					t.Errorf("no %s %s -> %s; produced: %v", w.kind, w.from, w.to, got)
				case tierRank(tier) > tierRank(w.minTier):
					t.Errorf("%s %s -> %s at %s, want %s or stronger", w.kind, w.from, w.to, tier, w.minTier)
				}
			}
		})
	}
}

// Two runs over the same files produce the same edges, in the same order, and
// the same database content.
func TestCorporaAreDeterministic(t *testing.T) {
	dirs, err := Corpora("corpora")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, d := range dirs {
		t.Run(filepath.Base(d), func(t *testing.T) {
			first, err := IndexEdges(ctx, d)
			if err != nil {
				t.Fatal(err)
			}
			digest, err := CorpusDigest(ctx, d)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				again, err := IndexEdges(ctx, d)
				if err != nil {
					t.Fatal(err)
				}
				if len(again) != len(first) {
					t.Fatalf("run %d: %d edges, first run %d", i, len(again), len(first))
				}
				for j := range first {
					if again[j] != first[j] {
						t.Fatalf("run %d edge %d: %+v, first run %+v", i, j, again[j], first[j])
					}
				}
				d2, err := CorpusDigest(ctx, d)
				if err != nil {
					t.Fatal(err)
				}
				if d2 != digest {
					t.Fatalf("run %d: content digest %s, first run %s", i, d2, digest)
				}
			}
		})
	}
}
