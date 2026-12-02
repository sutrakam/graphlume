package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDocsMakeNoUnsourcedLatencyClaims: no published page promises
// "sub-millisecond" anything. No benchmark in this repository measures it,
// and a latency claim nobody can reproduce is the first thing a reader
// checks and the last thing they believe after it fails. Review and planning
// notes are exempt; they quote claims to discuss them.
func TestDocsMakeNoUnsourcedLatencyClaims(t *testing.T) {
	root := filepath.Join("..", "..")
	banned := regexp.MustCompile(`(?i)sub-?millisecond|\bsub-ms\b`)
	exempt := map[string]bool{"rfc-review": true, "superpowers": true, "plans": true, "verification": true, "design": true}

	files := []string{"README.md", "llms.txt", "llms-full.txt", filepath.Join(".github", "SECURITY.md")}
	docs := filepath.Join(root, "docs")
	err := filepath.WalkDir(docs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && filepath.Dir(p) == docs && exempt[d.Name()] {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(p, ".md") {
			rel, _ := filepath.Rel(root, p)
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(filepath.Join(root, f)) //nolint:gosec // a document of this repository
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if banned.MatchString(line) {
				t.Errorf("%s:%d makes an unmeasured latency claim: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
