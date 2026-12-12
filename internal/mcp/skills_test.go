package mcp

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/packaging"
)

// TestSkillsReferenceRealActions: every action a shipped skill names exists
// at the front door, and every skill says to stop on an unreliable answer.
func TestSkillsReferenceRealActions(t *testing.T) {
	re := regexp.MustCompile(`action='([a-z_]+)'`)
	files := 0
	err := fs.WalkDir(packaging.Skills, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(p, ".md") && !strings.HasSuffix(p, ".mdc")) {
			return err
		}
		b, err := fs.ReadFile(packaging.Skills, p)
		if err != nil {
			return err
		}
		files++
		ms := re.FindAllStringSubmatch(string(b), -1)
		if len(ms) == 0 {
			t.Errorf("%s names no action", p)
		}
		for _, m := range ms {
			if !slices.Contains(frontdoorActions, m[1]) {
				t.Errorf("%s names unknown action %q", p, m[1])
			}
		}
		if !strings.Contains(string(b), "UNKNOWN") || !strings.Contains(string(b), "UNRELIABLE") {
			t.Errorf("%s lacks the stop rule", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files != 15 {
		t.Errorf("want 15 skill files (5 skills x 3 clients), got %d", files)
	}
}
