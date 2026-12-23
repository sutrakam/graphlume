package estate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repoWithRemote makes a repository with one committed file and a bare
// "origin" it could push to.
func repoWithRemote(t *testing.T) (repo, remote string) {
	t.Helper()
	base := t.TempDir()
	remote = filepath.Join(base, "origin.git")
	repo = filepath.Join(base, "app")
	runGit(t, base, "init", "--bare", "-q", remote)
	runGit(t, base, "init", "-q", repo)
	src := "package app\n\nfunc run() {\n\tlib.Do()\n}\n"
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "init")
	runGit(t, repo, "remote", "add", "origin", remote)
	return repo, remote
}

func TestChangesetNeverPushes(t *testing.T) {
	repo, remote := repoWithRemote(t)
	before := runGit(t, remote, "for-each-ref")
	workBefore := runGit(t, repo, "status", "--porcelain")

	cs := Open(t.TempDir())
	e, err := cs.Create(context.Background(), RepoPlan{Repo: "app", Root: repo, Sites: []Site{{Path: "main.go", Line: 4}}}, "Do", "Run")
	if err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, remote, "for-each-ref"); got != before {
		t.Fatalf("the remote changed:\n%s", got)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != workBefore {
		t.Fatalf("the working tree changed: %q", got)
	}
	if runGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD") == e.Branch {
		t.Fatal("the branch was checked out")
	}
	if got := runGit(t, repo, "show", e.Branch+":main.go"); !strings.Contains(got, "lib.Run()") {
		t.Fatalf("branch content:\n%s", got)
	}
	patch, err := os.ReadFile(e.Patch)
	if err != nil || !strings.Contains(string(patch), "+\tlib.Run()") {
		t.Fatalf("patch %s: %v\n%s", e.Patch, err, patch)
	}

	st, err := cs.Status(context.Background())
	if err != nil || len(st) != 1 || st[0].State != "pending" {
		t.Fatalf("status = %+v, %v", st, err)
	}
	runGit(t, repo, "merge", "-q", e.Branch)
	if st, _ = cs.Status(context.Background()); st[0].State != "merged" {
		t.Fatalf("after merge: %+v", st)
	}
	runGit(t, repo, "branch", "-q", "-D", e.Branch)
	if st, _ = cs.Status(context.Background()); st[0].State != "discarded" {
		t.Fatalf("after delete: %+v", st)
	}
}

// The package contains no push, fetch or remote call at all.
func TestChangesetSourceNamesNoNetworkGitVerb(t *testing.T) {
	src, err := os.ReadFile("changeset.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{`"push"`, `"fetch"`, `"pull"`, `"remote"`, `"clone"`} {
		if strings.Contains(string(src), verb) {
			t.Errorf("changeset.go names git verb %s", verb)
		}
	}
}

func TestChangesetRefusesAnEscapingPathAndAnExistingBranch(t *testing.T) {
	repo, _ := repoWithRemote(t)
	cs := Open(t.TempDir())
	_, err := cs.Create(context.Background(), RepoPlan{Repo: "app", Root: repo, Sites: []Site{{Path: "../x.go", Line: 1}}}, "Do", "Run")
	if err == nil {
		t.Fatal("an escaping path was accepted")
	}
	plan := RepoPlan{Repo: "app", Root: repo, Sites: []Site{{Path: "main.go", Line: 4}}}
	if _, err := cs.Create(context.Background(), plan, "Do", "Run"); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Create(context.Background(), plan, "Do", "Run"); err == nil {
		t.Fatal("a second change set reused the branch")
	}
}
