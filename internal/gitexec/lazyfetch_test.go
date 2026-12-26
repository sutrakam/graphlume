package gitexec

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestAMissingObjectRunsNoProgramOfTheRepository: git fetches an object that a
// promisor remote is said to have, with the ssh or upload-pack program the
// repository's config names.
func TestAMissingObjectRunsNoProgramOfTheRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the planted programs are shell scripts")
	}
	if Path() == "" {
		t.Skip("no git")
	}
	dir, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	plain := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput() //nolint:gosec // fixed arguments
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	evil := filepath.Join(dir, "evil.sh")
	if err := os.WriteFile(evil, []byte("#!/bin/sh\necho > '"+ran+"'\nexit 1\n"), 0o755); err != nil { //nolint:gosec // it has to be runnable to prove that it is not run
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plain("init", "-q")
	t.Setenv("GIT_SSH_COMMAND", evil) // what core.sshCommand sets; it wins over a wrapper in the environment
	plain("add", "a.txt")
	plain("commit", "-qm", "one")
	blob := plain("rev-parse", "HEAD:a.txt")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plain("config", "remote.origin.promisor", "true")
	plain("config", "core.sshCommand", evil)
	plain("config", "remote.origin.uploadpack", evil)
	plain("config", "protocol.allow", "always")
	for _, url := range []string{"ssh://host.invalid/x", dir, "ext::" + evil} {
		plain("config", "remote.origin.url", url)
		control, _ := exec.Command("git", "-C", dir, "cat-file", "-p", blob).CombinedOutput() //nolint:gosec // the control: git alone does run it
		if _, err := os.Stat(ran); err != nil {
			t.Errorf("%s: git alone did not run the planted program, so this proves nothing: %s", url, control)
		}
		_ = os.Remove(ran)
		for _, args := range [][]string{{"cat-file", "-p", blob}, {"diff", "HEAD"}, {"log", "-p"}} {
			if err := Command(context.Background(), dir, args...).Run(); err == nil {
				t.Errorf("%s: git %v succeeded without the object", url, args)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Errorf("%s: git %v ran the repository's program", url, args)
				_ = os.Remove(ran)
			}
		}
	}
}
