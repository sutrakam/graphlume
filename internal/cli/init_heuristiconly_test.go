package cli

import (
	"strings"
	"testing"
)

func TestInitSaysHeuristicOnly(t *testing.T) {
	parallelTest(t)
	var sb strings.Builder
	if !writeHeuristicOnlyNote(&sb, map[string]int{"php": 3, "swift": 1, "go": 9}) {
		t.Fatal("no note for a repository with PHP and Swift")
	}
	got := sb.String()
	for _, want := range []string{"PHP", "Swift", "heuristic only"} {
		if !strings.Contains(got, want) {
			t.Errorf("note lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Dart") {
		t.Errorf("note names a language the repository does not have:\n%s", got)
	}
	sb.Reset()
	if writeHeuristicOnlyNote(&sb, map[string]int{"go": 9}) || sb.Len() != 0 {
		t.Errorf("a Go-only repository got a note: %q", sb.String())
	}
}

func TestLanguagesNamesHeuristicOnly(t *testing.T) {
	parallelTest(t)
	out, err := run(t, t.TempDir(), "languages")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "heuristic only") || !strings.Contains(out, "dart") {
		t.Errorf("languages output lacks the heuristic-only line:\n%s", out)
	}
}
