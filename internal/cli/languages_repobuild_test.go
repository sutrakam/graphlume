package cli

import (
	"slices"
	"strings"
	"testing"
)

// Kotlin is in the typed tier, which is the heuristic's, and was listed as
// proved by scip-java with nothing saying scip-java runs the repository's own
// build. On okio, with that build not allowed, nothing proved a Kotlin call.
// The report now names the languages whose proof needs the build.
func TestTheLanguageReportSaysWhichProofsNeedTheRepositorysBuild(t *testing.T) {
	rep := buildLanguageReport()
	for _, l := range []string{"java", "kotlin", "scala"} {
		if !slices.Contains(rep.RepoBuildOnly, l) {
			t.Errorf("%s not listed as proved only by running the repository's build: %v", l, rep.RepoBuildOnly)
		}
	}
	if got := compilerIndexerFor("kotlin"); !strings.Contains(got, "--allow-repo-build") {
		t.Errorf("kotlin's compiler indexer reads %q, with no word that it runs the repository's build", got)
	}
}
