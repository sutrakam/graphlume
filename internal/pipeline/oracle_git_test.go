package pipeline

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// gitHistory returns the last n first-parent commits of repo, oldest first.
func gitHistory(t *testing.T, repo string, n int) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "rev-list", "--first-parent", //nolint:gosec // G204: a repo the developer names
		"--max-count="+strconv.Itoa(n), "--reverse", "HEAD").Output()
	if err != nil {
		t.Fatalf("git rev-list in %s: %v", repo, err)
	}
	return strings.Fields(string(out))
}

// gitTree reads every regular file of commit as a tree map, without a checkout.
func gitTree(t *testing.T, repo, commit string) map[string]string {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "archive", "--format=tar", commit).Output() //nolint:gosec // G204: as above
	if err != nil {
		t.Fatalf("git archive %s: %v", commit, err)
	}
	tree := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(out))
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		tree[hdr.Name] = string(b)
	}
	return tree
}

// replayGit replays the last n commits of repo through the oracle and shrinks
// every diverging step.
func replayGit(t *testing.T, label, repo string, n int) {
	t.Helper()
	commits := gitHistory(t, repo, n)
	if len(commits) < 2 {
		t.Skipf("%s has %d commits; need 2", repo, len(commits))
	}
	trees := func(i int) map[string]string { return gitTree(t, repo, commits[i]) }
	diverged := replay(t, label, len(commits), trees)
	for _, i := range diverged {
		from, to := gitTree(t, repo, commits[i-1]), gitTree(t, repo, commits[i])
		ops := shrinkStep(t, from, to)
		var b strings.Builder
		for _, op := range ops {
			switch {
			case op.write != "":
				fmt.Fprintf(&b, "  write %s\n", op.write)
			default:
				fmt.Fprintf(&b, "  remove %s\n", op.remove)
			}
		}
		t.Logf("%s/%d (%s..%s) shrinks to %d change(s):\n%s", label, i, commits[i-1][:10], commits[i][:10], len(ops), b.String())
	}
}

// TestOracleGitReplay replays real repositories named in GRAPHLUME_EQUIV_REPOS,
// a comma-separated list of path@commits (path alone means 20 commits).
func TestOracleGitReplay(t *testing.T) {
	spec := os.Getenv("GRAPHLUME_EQUIV_REPOS")
	if spec == "" {
		t.Skip("set GRAPHLUME_EQUIV_REPOS=path@N,... to replay git histories")
	}
	for _, item := range strings.Split(spec, ",") {
		repo, count, _ := strings.Cut(strings.TrimSpace(item), "@")
		n := 20
		if count != "" {
			v, err := strconv.Atoi(count)
			if err != nil {
				t.Fatalf("GRAPHLUME_EQUIV_REPOS: %q: %v", item, err)
			}
			n = v
		}
		t.Run(filepath.Base(repo), func(t *testing.T) { replayGit(t, "git/"+filepath.Base(repo), repo, n) })
	}
}

// TestOracleGitReplayDriver builds a three-commit repository and replays it,
// so the driver itself is tested without any real repository.
func TestOracleGitReplayDriver(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...) //nolint:gosec // G204: fixed arguments
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	commit := func(files map[string]string, msg string) {
		writeTree(t, repo, files)
		git("add", "-A")
		git("commit", "-q", "-m", msg)
	}
	commit(map[string]string{"a.go": "package p\n\nfunc A() { B() }\n", "b.go": "package p\n\nfunc B() {}\n"}, "one")
	commit(map[string]string{"b.go": "package p\n\nfunc B(x int) {}\n"}, "two")
	commit(map[string]string{"c.go": "package p\n\nfunc C() { B(1) }\n"}, "three")

	if got := gitHistory(t, repo, 10); len(got) != 3 {
		t.Fatalf("history has %d commits, want 3", len(got))
	}
	if tree := gitTree(t, repo, "HEAD"); len(tree) != 3 || tree["c.go"] == "" {
		t.Fatalf("HEAD tree = %v", tree)
	}
	replayGit(t, "git/driver", repo, 3)
}
