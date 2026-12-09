package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	gitcfg "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// initRepo creates a repository at dir with one commit holding content, or
// none when content is "".
func initRepo(t *testing.T, dir, content string) *gogit.Repository {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	repo, err := gogit.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if content != "" {
		commitFile(t, repo, dir, content)
	}
	return repo
}

func commitFile(t *testing.T, repo *gogit.Repository, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wt.Add("a.txt"); err != nil {
		t.Fatal(err)
	}
	sig := &object.Signature{Name: "t", Email: "t@example.invalid", When: time.Unix(1700000000, 0)}
	if _, err := wt.Commit(content, &gogit.CommitOptions{Author: sig, Committer: sig}); err != nil {
		t.Fatal(err)
	}
}

// consentCfg reads the recorded consents back as Load would.
func consentCfg(t *testing.T, userPath, root string) Config {
	t.Helper()
	uc, err := readUserConfigFile(userPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Defaults()
	applyUser(&cfg, uc)
	cfg.RepoRoot = root
	return cfg
}

// TestConsentRefusedForDifferentRepoAtSamePath: the yes to one repository's
// build does not carry over to a different repository later put at the same
// path, and the mismatch is reported.
func TestConsentRefusedForDifferentRepoAtSamePath(t *testing.T) {
	userPath := filepath.Join(t.TempDir(), "config.yml")
	root := filepath.Join(t.TempDir(), "repo")
	initRepo(t, root, "first")
	if err := AllowRepoBuild(userPath, root, "java"); err != nil {
		t.Fatal(err)
	}
	if !consentCfg(t, userPath, root).RepoBuildAllowed("java") {
		t.Fatal("the consent was not honoured for the repository it was given for")
	}

	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	initRepo(t, root, "someone else's repository")
	cfg := consentCfg(t, userPath, root)
	if cfg.RepoBuildAllowed("java") {
		t.Fatal("a different repository at the same path inherited the consent")
	}
	probs := cfg.RepoBuildConsentProblems()
	if len(probs) != 1 || !strings.Contains(probs[0], "java") || !strings.Contains(probs[0], "root commit") {
		t.Errorf("problems = %q, want one naming java and the root commit", probs)
	}

	// Saying yes again records the new identity, and the stale entry stops
	// being reported.
	if err := AllowRepoBuild(userPath, root, "java"); err != nil {
		t.Fatal(err)
	}
	cfg = consentCfg(t, userPath, root)
	if !cfg.RepoBuildAllowed("java") {
		t.Error("a fresh yes for the new repository was not honoured")
	}
	if p := cfg.RepoBuildConsentProblems(); len(p) != 0 {
		t.Errorf("problems after a fresh yes = %q, want none", p)
	}
}

// TestConsentIdentityFreshRepo: a repository with no commits and no origin is
// identified by inode plus path, and a first commit or an added origin asks
// again.
func TestConsentIdentityFreshRepo(t *testing.T) {
	userPath := filepath.Join(t.TempDir(), "config.yml")
	root := filepath.Join(t.TempDir(), "fresh")
	repo := initRepo(t, root, "")

	id := RepoIdentityOf(root)
	if id.RootCommit != "" || id.Origin != "" {
		t.Fatalf("fresh repository identity = %+v, want no commit and no origin", id)
	}
	if err := AllowRepoBuild(userPath, root, "rust"); err != nil {
		t.Fatal(err)
	}
	if !consentCfg(t, userPath, root).RepoBuildAllowed("rust") {
		t.Fatal("consent for a fresh repository was not honoured")
	}

	if _, err := repo.CreateRemote(&gitcfg.RemoteConfig{Name: "origin", URLs: []string{"https://example.invalid/a/b.git"}}); err != nil {
		t.Fatal(err)
	}
	if consentCfg(t, userPath, root).RepoBuildAllowed("rust") {
		t.Error("adding an origin did not ask again")
	}
	if err := AllowRepoBuild(userPath, root, "rust"); err != nil {
		t.Fatal(err)
	}
	commitFile(t, repo, root, "first")
	if consentCfg(t, userPath, root).RepoBuildAllowed("rust") {
		t.Error("a first commit did not ask again")
	}

	// A plain directory (not a repository) at a path is replaced by another.
	plain := filepath.Join(t.TempDir(), "plain")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AllowRepoBuild(userPath, plain, "rust"); err != nil {
		t.Fatal(err)
	}
	if !consentCfg(t, userPath, plain).RepoBuildAllowed("rust") {
		t.Fatal("consent for a plain directory was not honoured")
	}
	if RepoIdentityOf(plain).Inode == 0 {
		t.Skip("no inode on this system; the plain-directory replacement case needs one")
	}
	// Hold the old directory open under another name so its inode is not
	// reused by the replacement.
	moved := plain + ".old"
	if err := os.Rename(plain, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if consentCfg(t, userPath, plain).RepoBuildAllowed("rust") {
		t.Error("a different directory at the same path inherited the consent")
	}
}

// TestOldConsentWithoutIdentityAsksAgain: a consent recorded by an older
// build (path and languages only) no longer allows the build, and doctor's
// source of truth names it.
func TestOldConsentWithoutIdentityAsksAgain(t *testing.T) {
	userPath := filepath.Join(t.TempDir(), "config.yml")
	root := filepath.Join(t.TempDir(), "repo")
	initRepo(t, root, "first")
	old := "accuracy:\n  indexers:\n    repo_builds:\n      - path: " + root + "\n        languages: [java]\n"
	if err := os.WriteFile(userPath, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := consentCfg(t, userPath, root)
	if cfg.RepoBuildAllowed("java") {
		t.Fatal("a consent without an identity still allowed the build")
	}
	probs := cfg.RepoBuildConsentProblems()
	if len(probs) != 1 || !strings.Contains(probs[0], "java") || !strings.Contains(probs[0], "without a repository identity") {
		t.Errorf("problems = %q, want one naming java and the missing identity", probs)
	}
	if err := AllowRepoBuild(userPath, root, "java"); err != nil {
		t.Fatal(err)
	}
	if !consentCfg(t, userPath, root).RepoBuildAllowed("java") {
		t.Error("answering again did not record a consent that applies")
	}
}

func TestNormaliseOrigin(t *testing.T) {
	want := "example.invalid/team/proj"
	for _, in := range []string{
		"https://example.invalid/team/proj.git",
		"https://user@Example.invalid:443/team/proj/",
		"git@example.invalid:team/proj.git",
		"ssh://git@example.invalid:22/team/proj.git",
	} {
		if got := NormaliseOrigin(in); got != want {
			t.Errorf("NormaliseOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}
