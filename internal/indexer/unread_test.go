package indexer

import (
	"strings"
	"testing"
)

// TestWithoutPassSaysWhy: a language no compiler pass read is named with the
// reason: there is no indexer for it, or its indexer had no project to read.
func TestWithoutPassSaysWhy(t *testing.T) {
	langs := []LanguageFiles{{"dart", 2}, {"go", 9}, {"java", 3}, {"kotlin", 1}, {"php", 4}, {"python", 5}}
	got := WithoutPass(langs, map[Language]bool{LangPython: true})
	if len(got) != 2 {
		t.Fatalf("got %+v, want one entry for dart and php and one for java and kotlin", got)
	}
	if strings.Join(got[0].Languages, ",") != "dart,php" || got[0].Files != 6 || !strings.Contains(got[0].Reason, "no compiler indexer") {
		t.Errorf("no indexer: %+v", got[0])
	}
	if strings.Join(got[1].Languages, ",") != "java,kotlin" || got[1].Files != 4 || !strings.Contains(got[1].Reason, "Maven") {
		t.Errorf("no project: %+v", got[1])
	}
	// The plan is not known: only what holds whatever the plan says.
	if got := WithoutPass(langs, nil); len(got) != 1 || got[0].Languages[0] != "dart" {
		t.Errorf("without a plan: %+v", got)
	}
}
