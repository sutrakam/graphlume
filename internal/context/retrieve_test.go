package context

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestLexicalSeedPicksTheSymbolTheTaskNames pins WHICH symbol a lexically
// matched file contributes to the walk.
//
// This is a contract, not a preference. Expansion radiates from the seed, so
// seeding a file's first incidental helper instead of the function the task is
// about spends the walk's depth budget going the wrong way out of the right
// file. The original code took whichever unit came first, which made the choice
// depend on nothing the task said.
//
// The self bench cannot tell the two apart — it measured identical at 2/5 —
// which is exactly why the rule is pinned here instead of resting on a number
// that did not move.
func TestLexicalSeedPicksTheSymbolTheTaskNames(t *testing.T) {
	const fileID = int64(1)
	c := &catalogue{
		symbols: map[int64]model.Symbol{
			10: {ID: 10, Name: "init", FileID: fileID},
			11: {ID: 11, Name: "bufferPool", FileID: fileID},
			12: {ID: 12, Name: "RedactSecrets", FileID: fileID},
		},
		unitsByFile: map[int64][]int64{fileID: {10, 11, 12}},
	}
	in := Intent{Terms: []Term{{Text: "redact", Weight: 1, Stem: "redact"}}}
	th := DefaultTuning().Thresholds
	hits := map[int64]*lexicalHit{fileID: {fileID: fileID, terms: []string{"redact", "secret"}, weight: 2}}

	got := addLexicalSeeds(context.Background(), c, in, nil, hits, nil, th)
	if len(got) != 1 {
		t.Fatalf("expected exactly one seed from one matching file, got %d", len(got))
	}
	if got[0].symbolID != 12 {
		t.Errorf("seeded symbol %d (%q); the task names RedactSecrets, and seeding %q sends the walk out of the right file in the wrong direction",
			got[0].symbolID, c.symbols[got[0].symbolID].Name, c.symbols[got[0].symbolID].Name)
	}
}

// TestQueryFormsReachInflections: the full-text tables index code words and no
// longer stem, so the search itself must ask for a term's inflected forms. A
// task that says "payment" has to find a comment that says "payments", or the
// lexical gate never sees the one-term decoy it exists to keep out.
func TestQueryFormsReachInflections(t *testing.T) {
	got := queryForms(Term{Text: "payment"})
	for _, want := range []string{`"payment"`, `"payments"`} {
		if !contains(got, want) {
			t.Errorf("queryForms(payment) = %v, missing %s", got, want)
		}
	}
	got = queryForms(Term{Text: "processing", Stem: "process"})
	for _, want := range []string{`"processing"`, `"process"`, `"processes"`, `"processed"`} {
		if !contains(got, want) {
			t.Errorf("queryForms(processing) = %v, missing %s", got, want)
		}
	}
}
