package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// pinnedUse matches a third-party action pinned to a commit, with the tag it
// was resolved from kept as a comment: "owner/repo@<40 hex> # v4".
var pinnedUse = regexp.MustCompile(`([A-Za-z0-9_.\-]+/[A-Za-z0-9_.\-/]+)@[0-9a-f]{40} # (\S+)`)

// unpinActions rewrites each pinned action reference back to its tag form
// ("owner/repo@v4"), so a test can name the action and version it expects
// without caring which commit the tag resolved to.
func unpinActions(s string) string {
	return pinnedUse.ReplaceAllString(s, "$1@$2")
}

// TestWorkflowActionsArePinned holds every third-party action in the
// workflows and action.yml to a full commit SHA with its tag as a comment, so
// a moved tag cannot change what runs.
func TestWorkflowActionsArePinned(t *testing.T) {
	root := filepath.Join("..", "..")
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.yml"))
	files = append(files, filepath.Join(root, "action.yml"))
	uses := regexp.MustCompile(`(?m)^\s*-?\s*uses:\s*(\S+)(.*)$`)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range uses.FindAllStringSubmatch(string(raw), -1) {
			ref := m[1]
			if ref[0] == '.' || regexp.MustCompile(`^docker://`).MatchString(ref) {
				continue
			}
			if !pinnedUse.MatchString(ref + m[2]) {
				t.Errorf("%s: %q is not pinned to a commit SHA with its tag as a comment", filepath.Base(f), ref+m[2])
			}
		}
	}
}
