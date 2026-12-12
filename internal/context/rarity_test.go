package context

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// spread returns a term's matches: one file per id in [from, from+n), each at
// the given bm25.
func spread(from, n int64, score float64) map[int64]float64 {
	out := map[int64]float64{}
	for id := from; id < from+n; id++ {
		out[id] = score
	}
	return out
}

func TestRarityKeepsTheRareWordAndDiscountsTheCommonOne(t *testing.T) {
	in := ParseTask("never print a password from a config file")
	tm := termMatches{
		"password": spread(1, 10, -5),
		"file":     spread(1, 900, -1),
		"config":   spread(1, 400, -1),
		"print":    spread(1, 120, -1),
		"never":    spread(1, 300, -1),
	}
	got := map[string]Term{}
	for _, term := range weighByRarity(tm, 1000, in).Terms {
		got[term.Text] = term
	}
	if r := got["password"].Rarity; r != 1 {
		t.Errorf("the rarest term keeps its full weight; password rarity = %.2f", r)
	}
	if r := got["file"].Rarity; r >= 0.4 {
		t.Errorf("a word in 90%% of files must count for little; file rarity = %.2f", r)
	}
	if got["file"].Weight != got["password"].Weight {
		t.Error("rarity scales text evidence only; a term's grammar weight is unchanged")
	}
}

func TestRarityBarelyMovesASmallIndex(t *testing.T) {
	in := ParseTask("idempotency for payment callback processing")
	tm := termMatches{
		"idempotency": spread(1, 1, -5),
		"processing":  spread(1, 1, -5),
		"callback":    spread(1, 5, -2),
		"payment":     spread(1, 10, -1),
	}
	for _, term := range weighByRarity(tm, 12, in).Terms {
		if term.Rarity < 0.7 {
			t.Errorf("in a twelve-file index frequency is mostly chance; %s rarity = %.2f", term.Text, term.Rarity)
		}
	}
}

func TestLexicalHitsCreditALongFileWithEveryTermItHolds(t *testing.T) {
	in := ParseTask("blast radius edges")
	th := DefaultTuning().Thresholds
	th.LexicalLimit = 1
	// File 1 says each word weakly (a long file); 2, 3 and 4 are the short
	// files that each say one word best.
	tm := termMatches{
		"blast":  {1: -1, 2: -9},
		"radius": {1: -1, 3: -9},
		"edges":  {1: -1, 4: -9},
	}
	hits := lexicalHits(in, tm, th)
	h := hits[1]
	if h == nil || len(h.terms) != 3 {
		t.Fatalf("the long file holds all three terms; hit = %+v", h)
	}
	if h.weight >= 3 {
		t.Errorf("a term said weakly earns less than its full weight; weight = %.2f", h.weight)
	}
}

func TestQuestionWordsAreNotTerms(t *testing.T) {
	for _, term := range ParseTask("why does indexing twice give different results").Terms {
		if term.Text == "why" || term.Text == "does" {
			t.Errorf("%q is the grammar of a question, not a term", term.Text)
		}
	}
}

func TestNameCoveragePrefersTheWholeName(t *testing.T) {
	terms := ParseTask("find the tests that cover a function").Terms
	whole, _ := nameSignal("FindTests", terms)
	part, _ := nameSignal("FindTestsForTarget", terms)
	if whole <= part {
		t.Errorf("FindTests (%.3f) must outrank FindTestsForTarget (%.3f): the task names all of it", whole, part)
	}
	sentence, _ := nameSignal("TestFindOverTheRealRegistryWithCoverage", terms)
	if sentence >= part {
		t.Errorf("a sentence-long name sharing two words (%.3f) must rank below a shorter one (%.3f)", sentence, part)
	}
}

func TestOnlyTypesAreTestsByName(t *testing.T) {
	if testTypeKind(model.KindFunction) || testTypeKind(model.KindMethod) {
		t.Error("a function is a test by where it lives, not by its name")
	}
	if !testTypeKind(model.KindClass) {
		t.Error("CallbackControllerTest, a class, is a test by its name")
	}
}

func TestSampleDataIsDownRankedUnlessTheTaskNamesIt(t *testing.T) {
	plain := ParseTask("stop the blast radius at unreliable edges")
	if !sampleDataPath("fixtures/langs/dart/shapes.dart", plain) {
		t.Error("a fixture tree is sample data for a task that does not name it")
	}
	if sampleDataPath("internal/capability/impact/impact.go", plain) {
		t.Error("code outside a fixture tree is not sample data")
	}
	if sampleDataPath("fixtures/langs/dart/shapes.dart", ParseTask("the dart fixture parses shapes")) {
		t.Error("a task that names the fixture keeps it at full weight")
	}
}
