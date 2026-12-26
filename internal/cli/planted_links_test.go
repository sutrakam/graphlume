package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/auditfile"
	"github.com/sutrakam/graphlume/internal/autorun"
)

// plantLink puts a link to a file outside dir at dir/rel, as a repository can
// commit one, and returns a check that the file was left alone.
func plantLink(t *testing.T, dir, rel string) (intact func()) {
	t.Helper()
	outside := filepath.Join(t.TempDir(), "mine.txt")
	if err := os.WriteFile(outside, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(at), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, at); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	return func() {
		t.Helper()
		if b, err := os.ReadFile(outside); err != nil || string(b) != "mine\n" {
			t.Errorf("a file outside was written through %s: %q %v", rel, b, err)
		}
	}
}

func gitInit(t *testing.T, dir string, add ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, args := range [][]string{{"init", "-q"}, append([]string{"add", "-f"}, add...)} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil { //nolint:gosec // fixed arguments
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestStateFilesAreNotWrittenThroughLinks(t *testing.T) {
	for _, c := range []struct {
		rel   string
		write func(meta string) error
	}{
		{autorun.FileName, func(m string) error { return autorun.WriteOutcome(m, time.Now(), time.Second, nil, 0) }},
		{autorun.SelfHealFile, func(m string) error { return autorun.WriteSelfHeal(m, time.Now(), "x") }},
		{refreshStampName, func(m string) error { return writeRefreshStamp(m, time.Now()) }},
		{refreshStampName + ".tmp", func(m string) error { return writeRefreshStamp(m, time.Now()) }},
	} {
		meta := t.TempDir()
		intact := plantLink(t, meta, c.rel)
		if err := c.write(meta); err != nil {
			t.Errorf("%s: %v", c.rel, err)
		}
		intact()
	}
	// The audit log's own chain head.
	meta := t.TempDir()
	log := filepath.Join(meta, "audit.jsonl")
	intact := plantLink(t, meta, "audit.jsonl.head.tmp")
	w, err := auditfile.Open(log, auditfile.Options{Chain: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("{\"a\":1}\n")); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	intact()
}

func TestSessionHookIsNotWrittenThroughLinks(t *testing.T) {
	for _, rel := range []string{".claude/settings.json.tmp", ".claude/settings.json"} {
		root := t.TempDir()
		intact := plantLink(t, root, rel)
		gitInit(t, root, ".claude")
		_, _, _ = installSessionHook(root, false)
		intact()
	}
	// The directory itself a link to the user's own configuration.
	root, home := t.TempDir(), t.TempDir()
	if err := os.Symlink(home, filepath.Join(root, ".claude")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	gitInit(t, root, ".claude")
	if _, _, err := installSessionHook(root, false); err == nil {
		t.Error("a hook was installed through a linked .claude")
	}
	if ents, _ := os.ReadDir(home); len(ents) != 0 {
		t.Errorf("the linked directory was written to: %v", ents)
	}
}

func TestALessonIsNotWrittenThroughALink(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, IndexDir, lessonsFile)
	intact := plantLink(t, root, filepath.Join(IndexDir, lessonsFile))
	if err := appendLesson(path, lesson{Task: "x"}); err == nil {
		t.Error("a lesson was appended through a link")
	}
	intact()
	root = t.TempDir()
	if err := appendLesson(filepath.Join(root, IndexDir, lessonsFile), lesson{Task: "x"}); err != nil {
		t.Errorf("a plain lesson: %v", err)
	}
}

// TestACommittedIndexDirIsRefusedInAnyCase: macOS and Windows open
// .GraphLume/ as .graphlume/, while git tells them apart.
func TestACommittedIndexDirIsRefusedInAnyCase(t *testing.T) {
	for _, name := range []string{".graphlume", ".GraphLume"} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, name), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name, "index.db"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitInit(t, root, name)
		if err := refuseTrackedIndexDir(root); err == nil {
			t.Errorf("%s/ is committed and was not refused", name)
		}
		if !gitTracksIndex(t.Context(), filepath.Join(root, IndexDir, IndexFile)) {
			t.Errorf("%s/index.db is committed and was not noticed", name)
		}
	}
}
