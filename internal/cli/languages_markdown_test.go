package cli

import (
	"strings"
	"testing"
)

// TestTheLanguagesReferenceMatches: docs/reference/languages.md is the output
// of `graphlume languages --format markdown`. A tier count or a framework
// typed into another page drifted with nothing failing; this page cannot.
func TestTheLanguagesReferenceMatches(t *testing.T) {
	parallelTest(t)
	out, err := run(t, t.TempDir(), "languages", "--format", "markdown")
	if err != nil {
		t.Fatalf("languages --format markdown: %v\n%s", err, out)
	}
	page := repoFile(t, "docs/reference/languages.md")
	if out != page {
		wl, gl := strings.Split(out, "\n"), strings.Split(page, "\n")
		line := 0
		for line < len(wl) && line < len(gl) && wl[line] == gl[line] {
			line++
		}
		t.Errorf("docs/reference/languages.md is not what `graphlume languages --format markdown` prints (first difference at line %d); run scripts/sync-languages-reference.sh", line+1)
	}
}

func TestLanguageRowsCoverEveryLanguageOnce(t *testing.T) {
	parallelTest(t)
	rep := buildLanguageReport()
	rows := languageRows(rep)
	if len(rows) != rep.Total {
		t.Fatalf("%d rows for %d languages", len(rows), rep.Total)
	}
	by := map[string]languageRow{}
	for _, r := range rows {
		if _, dup := by[r.Language]; dup {
			t.Errorf("%s has two rows", r.Language)
		}
		by[r.Language] = r
	}
	for lang, want := range map[string]string{
		"go": "go/types", "kotlin": "scip-java", "c": "scip-clang", "vue": "scip-typescript",
		"c_sharp": "scip-dotnet", "rust": "rust-analyzer", "ruby": "scip-ruby", "python": "scip-python",
		"php": "none (heuristic only)",
	} {
		if got := by[lang].Indexer; got != want {
			t.Errorf("%s compiler indexer = %q, want %q", lang, got, want)
		}
	}
	for _, l := range rep.HeuristicOnly {
		if by[l].Indexer != "none (heuristic only)" {
			t.Errorf("%s is heuristic only but its row says %q", l, by[l].Indexer)
		}
	}
	if !strings.Contains(by["java"].Routes, "spring") || !strings.Contains(by["java"].ORMs, "jpa") {
		t.Errorf("java row = %+v, want spring among its routes and jpa among its ORMs", by["java"])
	}
	if by["go"].ORMs != "ent, gorm" {
		t.Errorf("go ORMs = %q, want \"ent, gorm\"", by["go"].ORMs)
	}
}

func TestLanguagesRefusesAnUnknownFormat(t *testing.T) {
	parallelTest(t)
	_, err := run(t, t.TempDir(), "languages", "--format", "html")
	if err == nil || exitFor(err, false) != exitCodeUsage {
		t.Fatalf("languages --format html: %v (exit %d), want a usage error (exit 2)", err, exitFor(err, false))
	}
}
