package cli

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/doccheck"
)

// Shipped docs make no claim the project has not measured or does not meet.
// Internal and research documents (excluded from publishing) may discuss
// these phrases; published ones may not use them.
func TestShippedDocsMakeNoBannedClaims(t *testing.T) {
	parallelTest(t)
	banned := []*regexp.Regexp{
		regexp.MustCompile(`(?i)sub-?millisecond`),
		regexp.MustCompile(`(?i)\bsub-ms\b`),
		regexp.MustCompile(`<\s?1\s?ms`),
		regexp.MustCompile(`(?i)SLSA (Build )?(L|Level )3`),
		regexp.MustCompile(`(?i)blocks? enterprise`),
	}
	// Internal notes, absent from the public tree.
	skip := []string{"docs/rfc-review/", "docs/plans/", "docs/design/", "docs/verification/", "docs/superpowers/", // publish: private path
		"docs/concepts/", "docs/internal/", "docs/architecture-gtm-audit", "docs/competitive-cto-strategy",
		"docs/architecture-and-implementation.md", "docs/scaling-challenges-for-architect-review.md", "CHANGELOG.md"} // publish: private path
	root := filepath.Join("..", "..")
	var files []string
	for _, rel := range doccheck.VisibleFiles(root) {
		if !strings.HasSuffix(rel, ".md") || strings.Contains(rel, "node_modules/") {
			continue
		}
		skipped := false
		for _, sk := range skip {
			if strings.HasPrefix(rel, sk) {
				skipped = true
			}
		}
		if !skipped {
			files = append(files, rel)
		}
	}
	for _, f := range files {
		for i, line := range strings.Split(repoFile(t, f), "\n") {
			for _, re := range banned {
				if re.MatchString(line) {
					t.Errorf("%s:%d makes a banned claim (%s): %s", f, i+1, re, strings.TrimSpace(line))
				}
			}
		}
	}
	readme := repoFile(t, "README.md")
	for _, want := range []string{"## When not to use GraphLume", "SLSA Build L2", "AUTHORS", "TRADEMARKS.md"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md lacks %q", want)
		}
	}
	if !strings.Contains(repoFile(t, ".github/SECURITY.md"), "## Response targets") {
		t.Error("SECURITY.md has no response targets")
	}
}
