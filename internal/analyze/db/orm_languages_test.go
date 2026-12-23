package db

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/parse"
)

// TestORMFrameworksMatchTheExtractors: every framework name an extractor
// stamps on an ORMStatement (emit, ormDeclarations, ormSites) has its
// languages in ORMFrameworks, and the map names no other.
func TestORMFrameworksMatchTheExtractors(t *testing.T) {
	files, err := filepath.Glob("orm*.go")
	if err != nil {
		t.Fatal(err)
	}
	lit := regexp.MustCompile(`(?:emit|ormDeclarations|ormSites)\("([a-z]+)"`)
	emitted := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f) // #nosec G304 -- this package's own source
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range lit.FindAllStringSubmatch(string(src), -1) {
			emitted[m[1]] = true
		}
	}
	var want, got []string
	for k := range emitted {
		want = append(want, k)
	}
	orms := ORMFrameworks()
	for k := range orms {
		got = append(got, k)
	}
	sort.Strings(want)
	sort.Strings(got)
	if strings.Join(want, ",") != strings.Join(got, ",") {
		t.Errorf("ORMFrameworks has %v; the extractors emit %v", got, want)
	}
	grammars := parse.Tiers()
	for k, langs := range orms {
		if len(langs) == 0 || !slices.IsSorted(langs) {
			t.Errorf("%s languages %v: want a sorted, non-empty list", k, langs)
		}
		for _, l := range langs {
			if _, ok := grammars[l]; !ok {
				t.Errorf("%s names %q, which is no grammar", k, l)
			}
		}
	}
}
