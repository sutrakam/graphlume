package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() && (rel == ".git" || rel == ".claude" || rel == "dist" || strings.Contains(rel, "node_modules")) {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(rel, ".md") {
			for _, s := range skip {
				if strings.HasPrefix(rel, s) {
					return nil
				}
			}
			files = append(files, rel)
		}
		return nil
	})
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
