package questions

import (
	"fmt"
	"testing"
)

func TestSuggestedQuestionsMixedTypes(t *testing.T) {
	var s Signals
	for i := 0; i < 5; i++ {
		s.Ambiguous = append(s.Ambiguous, AmbiguousSignal{Name: fmt.Sprintf("Run%d", i), References: int64(9 - i)})
		s.Bridges = append(s.Bridges, BridgeSignal{Path: fmt.Sprintf("b%d.go", i), Score: 0.2})
		s.Isolated = append(s.Isolated, IsolatedSignal{Name: fmt.Sprintf("orphan%d", i), Path: "x.go", Line: i + 1})
	}
	s.LowCohesion = []CohesionSignal{{ID: "pkg/a.go", Label: "pkg", Files: 4, Internal: 1, External: 5}}

	got := Compose(s, 0)
	if len(got) != MaxQuestions {
		t.Fatalf("got %d questions, want the cap %d", len(got), MaxQuestions)
	}
	// Interleaved by type: the first four are one of each, not four of one.
	seen := map[Kind]bool{}
	for _, q := range got[:4] {
		seen[q.Kind] = true
	}
	if len(seen) != 4 {
		t.Errorf("first four questions cover %d kinds, want 4: %+v", len(seen), got[:4])
	}
	// Within a kind the input order (strongest first) is kept.
	if got[0].Kind != KindAmbiguous || got[0].Subject != "Run0" {
		t.Errorf("first question = %+v, want the strongest ambiguous name", got[0])
	}
	for _, q := range got {
		if q.Question == "" || q.Evidence == "" {
			t.Errorf("question without text or evidence: %+v", q)
		}
	}

	// A kind with nothing to ask is skipped, not padded.
	only := Compose(Signals{Isolated: s.Isolated[:2]}, 0)
	if len(only) != 2 {
		t.Errorf("got %d questions from two isolated symbols, want 2", len(only))
	}
	if len(Compose(Signals{}, 0)) != 0 {
		t.Error("no signals must give no questions")
	}
	if n := len(Compose(s, 3)); n != 3 {
		t.Errorf("max 3 gave %d", n)
	}
	if n := len(Compose(s, 50)); n != MaxQuestions {
		t.Errorf("max 50 gave %d, want the cap %d", n, MaxQuestions)
	}
}
