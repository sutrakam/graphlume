package context

import (
	"reflect"
	"testing"
)

// repoSpecificRules is a fixture: rules tied to one codebase's vocabulary
// belong with the tests that exercise the engine, not in the shipped lexicon.
var repoSpecificRules = []conceptRule{
	{
		triggers: []string{"blast radius", "unreliable edge"},
		terms:    []string{"confidence", "floor", "impact"},
	},
	{
		triggers:      []string{"print a password"},
		requiredWords: []string{"password"},
		terms:         []string{"redact", "redaction"},
	},
}

func lexiconTerm(in Intent, text string) (Term, bool) {
	for _, tm := range in.Terms {
		if tm.Text == text {
			return tm, true
		}
	}
	return Term{}, false
}

func TestLexiconExpandsAuthQuestion(t *testing.T) {
	in := ParseTask("how does login work for returning users")
	for _, want := range []string{"auth", "session", "token"} {
		tm, ok := lexiconTerm(in, want)
		if !ok {
			t.Fatalf("lexicon term %q missing from %v", want, termTexts(in))
		}
		if tm.Weight != weightLexicon || tm.Weight >= weightNoun {
			t.Errorf("%q weight = %v, want the discounted %v", want, tm.Weight, weightLexicon)
		}
	}
	if len(in.Lexicon) == 0 {
		t.Error("Lexicon is empty; items found through it could not be tagged")
	}
}

func TestLexiconIgnoredForIdentifierTask(t *testing.T) {
	in := ParseTask("how does SessionStore handle login")
	if len(in.Lexicon) != 0 {
		t.Errorf("Lexicon = %v for a task that names an identifier", in.Lexicon)
	}
	if _, ok := lexiconTerm(in, "credential"); ok {
		t.Error("lexicon term added to an identifier task")
	}
}

func TestLexiconCapsAddedTerms(t *testing.T) {
	in := ParseTask("login cache database retry logging configuration validation permission")
	if len(in.Lexicon) > maxLexiconTerms {
		t.Errorf("lexicon added %d terms %v, cap is %d", len(in.Lexicon), in.Lexicon, maxLexiconTerms)
	}
	if len(in.Lexicon) == 0 {
		t.Error("lexicon added nothing")
	}
	// The engine is repository-neutral: fixture rules drive it only when passed in.
	got := expandConcepts(repoSpecificRules, "what is the blast radius", 10)
	if !reflect.DeepEqual(got, []string{"confidence", "floor", "impact"}) {
		t.Errorf("fixture rules gave %v", got)
	}
	if got := expandConcepts(conceptRules, "what is the blast radius", 10); len(got) != 0 {
		t.Errorf("shipped lexicon carries repository-specific rules: %v", got)
	}
}

func TestLexiconNeverRaisesConfidence(t *testing.T) {
	in := ParseTask("how does login work")
	if !lexiconOnly(in, []string{"auth", "token"}) {
		t.Error("a match on lexicon terms alone is not recognised as lexicon-only")
	}
	if lexiconOnly(in, []string{"auth", "login"}) {
		t.Error("a match that includes a word the author wrote was treated as lexicon-only")
	}
	if lexiconOnly(ParseTask("fix SessionStore"), []string{"auth"}) {
		t.Error("an identifier task has no lexicon terms")
	}
	// A word the author wrote keeps its own, higher weight.
	if tm, _ := lexiconTerm(in, "login"); tm.Weight != weightNoun {
		t.Errorf("author's word login weight = %v, want %v", tm.Weight, weightNoun)
	}
}
