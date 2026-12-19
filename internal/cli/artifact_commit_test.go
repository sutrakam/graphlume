package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// CLI end-to-end CFG-10: snapshot pull installed another repository's index
// as READY, and index import installed one whose manifest commit was edited.
func TestArtifactsOfAnotherCommitAreRefused(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	snap := packTo(t, root)
	dir := exportTo(t, root)

	unrelated := isolate(t)
	writeFiles(t, unrelated, map[string]string{"m.go": "package m\n"})
	gitRun(t, unrelated, "init", "-q", "-b", "main")
	gitRun(t, unrelated, "add", "-A")
	gitRun(t, unrelated, "commit", "-q", "-m", "m")
	if out, err := run(t, unrelated, "snapshot", "pull", "--from", snap); err == nil || !strings.Contains(err.Error(), "does not hold") {
		t.Errorf("another repository's snapshot was installed: %v\n%s", err, out)
	}
	if out, err := run(t, unrelated, "index", "import", dir); err == nil || !strings.Contains(err.Error(), "does not hold") {
		t.Errorf("another repository's export was imported: %v\n%s", err, out)
	}

	// The manifest's checksum covers index.db only, so its commit is checked
	// against the database.
	mani := filepath.Join(dir, indexArtifactMani)
	b, err := os.ReadFile(mani)
	must(t, err)
	head := gitRun(t, root, "rev-parse", "HEAD")
	edited := strings.Replace(string(b), head, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", 1)
	if edited == string(b) {
		t.Fatalf("fixture: the manifest does not name HEAD %s:\n%s", head, b)
	}
	must(t, os.WriteFile(mani, []byte(edited), 0o600))
	other := cloneOf(t, root)
	if out, err := run(t, other, "index", "import", dir); err == nil || !strings.Contains(err.Error(), "manifest says commit") {
		t.Errorf("an export with an edited commit was imported: %v\n%s", err, out)
	}
}
