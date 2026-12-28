package sharedstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/store"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := gitexec.Command(context.Background(), dir, args...)
	cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo makes a repository with n commits and returns its root and the
// commits, oldest first.
func newRepo(t *testing.T, n int) (string, []string) {
	t.Helper()
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	var commits []string
	for i := range n {
		if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(strings.Repeat("x", i+1)), 0o600); err != nil {
			t.Fatal(err)
		}
		git(t, root, "add", "f.txt")
		git(t, root, "commit", "-q", "-m", "c")
		commits = append(commits, git(t, root, "rev-parse", "HEAD"))
	}
	return root, commits
}

// machine sets the stamp key a test's indexes are made with.
func machine(t *testing.T, key string) func() ([]byte, error) {
	t.Helper()
	f := func() ([]byte, error) { return []byte(key), nil }
	store.SetStampKey(f)
	t.Cleanup(func() { store.SetStampKey(nil) })
	return f
}

// builtIndex makes a migrated, stamped index at path.
func builtIndex(t *testing.T, path string) {
	t.Helper()
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := store.Migrate(ctx, db.DB, time.Now().Unix); err != nil {
		t.Fatal(err)
	}
}

func stampOf(t *testing.T, path string, key []byte) (store.StampState, string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: path, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st, err := store.ReadStamp(ctx, db.DB, key)
	if err != nil {
		t.Fatal(err)
	}
	var nonce string
	_ = db.QueryRowContext(ctx, `SELECT nonce FROM index_stamp WHERE id = 1`).Scan(&nonce)
	return st, nonce
}

func testBase(t *testing.T) {
	t.Helper()
	base := filepath.Join(t.TempDir(), "stores")
	old := BaseDir
	BaseDir = func() string { return base }
	t.Cleanup(func() { BaseDir = old })
	t.Setenv(EnvShared, "")
}

func TestKeyIsSharedByClonesWithOneOrigin(t *testing.T) {
	a, _ := newRepo(t, 1)
	b, _ := newRepo(t, 1)
	git(t, a, "remote", "add", "origin", "https://example.com/acme/app.git")
	git(t, b, "remote", "add", "origin", "git@example.com:acme/app")
	ka, err := Key(a)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := Key(b)
	if err != nil {
		t.Fatal(err)
	}
	if ka != kb || len(ka) != 32 {
		t.Fatalf("keys %q and %q: want one 32-hex key for one origin", ka, kb)
	}
	c, _ := newRepo(t, 1)
	kc, err := Key(c)
	if err != nil || kc == ka || kc == "" {
		t.Fatalf("a repository with no origin: key %q, %v", kc, err)
	}
	if _, err := Key(t.TempDir()); err == nil {
		t.Fatal("a directory that is not a repository has no key")
	}
}

func TestSeededIndexIsRestamped(t *testing.T) {
	testBase(t)
	key := machine(t, "machine-one")
	root, commits := newRepo(t, 3)
	head := commits[2]
	s, err := Open(root, "settings-a", key)
	if err != nil {
		t.Fatal(err)
	}
	built := filepath.Join(t.TempDir(), "index.db")
	builtIndex(t, built)
	if err := s.CommitIndex(commits[1], "settings-a", built); err != nil {
		t.Fatal(err)
	}
	_, srcNonce := stampOf(t, s.committedPath(commits[1], "settings-a"), []byte("machine-one"))

	// A second checkout of the same repository, at HEAD: the nearest
	// ancestor's index is seeded.
	from, ok := s.Seed(root, head)
	if !ok || from != commits[1] {
		t.Fatalf("Seed = %q, %v; want the ancestor %s", from, ok, commits[1])
	}
	seeded := filepath.Join(root, ".graphlume", "index.db")
	st, nonce := stampOf(t, seeded, []byte("machine-one"))
	if st != store.StampValid {
		t.Fatalf("the seeded index's stamp is %v, want valid", st)
	}
	if nonce == "" || nonce == srcNonce {
		t.Fatalf("the seeded index kept the store copy's stamp (%q); want a new one", nonce)
	}
	if _, ok := ReadPointer(root); !ok {
		t.Fatal("seeding wrote no .graphlume/store.json")
	}
	// An index already there is never replaced.
	if _, ok := s.Seed(root, head); ok {
		t.Fatal("Seed replaced an existing index")
	}

	// A committed index whose stamp this machine did not make is not seeded.
	other, commits2 := newRepo(t, 1)
	s2, err := Open(other, "settings-a", func() ([]byte, error) { return []byte("machine-two"), nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.CommitIndex(commits2[0], "settings-a", built); err != nil {
		t.Fatal(err)
	}
	if from, ok := s2.Seed(other, commits2[0]); ok {
		t.Fatalf("seeded %s from an index stamped under another key", from)
	}
	if _, err := os.Stat(filepath.Join(other, ".graphlume", "index.db")); err == nil {
		t.Fatal("a refused seed left an index behind")
	}
}

func TestForeignOwnedStoreRefused(t *testing.T) {
	testBase(t)
	key := machine(t, "machine-one")
	root, _ := newRepo(t, 1)
	if _, err := Open(root, "s", key); err != nil {
		t.Fatal(err)
	}
	old := currentUID
	currentUID = func() int { return os.Getuid() + 1 }
	t.Cleanup(func() { currentUID = old })
	if _, err := Open(root, "s", key); err == nil || !strings.Contains(err.Error(), "owned by") {
		t.Fatalf("Open of a store another user owns: %v; want a refusal", err)
	}
	currentUID = old

	// A store directory others can write is refused too.
	k, _ := Key(root)
	if err := os.Chmod(filepath.Join(BaseDir(), k), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root, "s", key); err == nil || !strings.Contains(err.Error(), "writable") {
		t.Fatalf("Open of a world-writable store: %v; want a refusal", err)
	}
}

func TestSettingsChangeMissesCommittedIndex(t *testing.T) {
	testBase(t)
	key := machine(t, "machine-one")
	root, commits := newRepo(t, 1)
	built := filepath.Join(t.TempDir(), "index.db")
	builtIndex(t, built)
	a, err := Open(root, SettingsHash("index:\n  exclude: [a]\n"), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.CommitIndex(commits[0], a.SettingsHash, built); err != nil {
		t.Fatal(err)
	}
	b, err := Open(root, SettingsHash("index:\n  exclude: [b]\n"), key)
	if err != nil {
		t.Fatal(err)
	}
	if from, ok := b.Seed(root, commits[0]); ok {
		t.Fatalf("seeded from %s under different settings", from)
	}
	if _, ok := a.Seed(root, commits[0]); !ok {
		t.Fatal("the same settings missed the committed index")
	}
}

func TestCommittedIndexIsImmutable(t *testing.T) {
	testBase(t)
	key := machine(t, "machine-one")
	root, commits := newRepo(t, 1)
	built := filepath.Join(t.TempDir(), "index.db")
	builtIndex(t, built)
	s, err := Open(root, "s", key)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CommitIndex(commits[0], "s", built); err != nil {
		t.Fatal(err)
	}
	p := s.committedPath(commits[0], "s")
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o222 != 0 {
		t.Fatalf("committed index mode %v; want read-only", fi.Mode().Perm())
	}
	// Publishing the same commit again is a no-op, not an overwrite.
	if err := s.CommitIndex(commits[0], "s", built); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitIndex("../x", "s", built); err == nil {
		t.Fatal("a commit that is not a hash was accepted")
	}
}

func TestStorePruneKeepsBranchTips(t *testing.T) {
	testBase(t)
	key := machine(t, "machine-one")
	root, commits := newRepo(t, 6)
	// A side branch from commits[1] with one commit of its own.
	git(t, root, "checkout", "-q", "-b", "side", commits[1])
	if err := os.WriteFile(filepath.Join(root, "g.txt"), []byte("g"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "g.txt")
	git(t, root, "commit", "-q", "-m", "side")
	side := git(t, root, "rev-parse", "HEAD")
	git(t, root, "checkout", "-q", "main")
	// A commit no branch reaches any longer.
	git(t, root, "checkout", "-q", "-b", "gone", commits[0])
	if err := os.WriteFile(filepath.Join(root, "h.txt"), []byte("h"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "h.txt")
	git(t, root, "commit", "-q", "-m", "gone")
	gone := git(t, root, "rev-parse", "HEAD")
	git(t, root, "checkout", "-q", "main")
	git(t, root, "branch", "-q", "-D", "gone")

	built := filepath.Join(t.TempDir(), "index.db")
	builtIndex(t, built)
	s, err := Open(root, "s", key)
	if err != nil {
		t.Fatal(err)
	}
	all := append(append([]string{}, commits...), side, gone)
	old := time.Now().Add(-60 * 24 * time.Hour)
	for _, c := range all {
		if err := s.CommitIndex(c, "s", built); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(filepath.Dir(s.committedPath(c, "s")), old, old)
	}
	// A recent index of a commit no tip keeps is kept for its age.
	recent := gone
	now := time.Now()
	_ = os.Chtimes(filepath.Dir(s.committedPath(recent, "s")), now, now)

	removed, err := s.Prune(root, 3, 30*24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	keep := map[string]bool{commits[5]: true, commits[4]: true, commits[3]: true, side: true, commits[1]: true, commits[0]: true, recent: true}
	for _, c := range all {
		_, err := os.Stat(s.committedPath(c, "s"))
		if keep[c] && err != nil {
			t.Errorf("pruned %s, which a tip keeps", c[:8])
		}
		if !keep[c] && err == nil {
			t.Errorf("kept %s, which no tip keeps and is old", c[:8])
		}
	}
	if removed != 1 {
		t.Fatalf("removed %d, want 1 (commits[2])", removed)
	}
}

func TestSharedStoreOff(t *testing.T) {
	off, on := false, true
	for _, tc := range []struct {
		env  string
		cfg  *bool
		want bool
	}{
		{"", nil, true},
		{"", &on, true},
		{"", &off, false},
		{"off", nil, false},
		{"0", &on, false},
		{"on", &off, true},
	} {
		t.Setenv(EnvShared, tc.env)
		if got := Enabled(tc.cfg); got != tc.want {
			t.Errorf("env %q, config %v: Enabled = %v, want %v", tc.env, tc.cfg, got, tc.want)
		}
	}
}

// A repository with an origin is keyed by it alone: Key never walks the
// history to the root commit, which on a long history costs seconds on
// every refresh.
func TestKeyWithOriginSkipsRootCommitWalk(t *testing.T) {
	a, _ := newRepo(t, 2)
	git(t, a, "remote", "add", "origin", "https://example.com/acme/app.git")
	walked := 0
	old := repoIdentityOf
	repoIdentityOf = func(root string) config.RepoIdentity { walked++; return old(root) }
	t.Cleanup(func() { repoIdentityOf = old })
	if _, err := Key(a); err != nil {
		t.Fatal(err)
	}
	if walked != 0 {
		t.Fatalf("Key read the full identity %d times for a repository with an origin", walked)
	}
	b, _ := newRepo(t, 1)
	if _, err := Key(b); err != nil || walked != 1 {
		t.Fatalf("a repository with no origin: %v, identity read %d times, want 1", err, walked)
	}
	if _, err := Key(t.TempDir()); !errors.Is(err, ErrNoStore) {
		t.Fatalf("not a repository: %v, want ErrNoStore", err)
	}
}

// The daily prune keeps the parse cache in bounds too: the cache of a parser
// identity nothing has written to for a week is removed with it.
func TestPruneIfDuePrunesParseCache(t *testing.T) {
	testBase(t)
	root, _ := newRepo(t, 1)
	s, err := Open(root, "s", machine(t, "machine-one"))
	if err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(s.ParseCacheDir(), strings.Repeat("ab", 32))
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PruneIfDue(root, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the stale parse cache survived the daily prune: %v", err)
	}
}

func TestFindCommittedResolvesPrefixAndRefusesUnknown(t *testing.T) {
	testBase(t)
	key := machine(t, "machine-one")
	root, commits := newRepo(t, 2)
	built := filepath.Join(t.TempDir(), "index.db")
	builtIndex(t, built)
	s, err := Open(root, SettingsHash("x"), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CommitIndex(commits[0], s.SettingsHash, built); err != nil {
		t.Fatal(err)
	}
	want := s.committedPath(commits[0], s.SettingsHash)
	for _, ref := range []string{commits[0], commits[0][:8]} {
		got, err := FindCommitted(root, ref)
		if err != nil || got != want {
			t.Fatalf("FindCommitted(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	if _, err := FindCommitted(root, commits[1]); !errors.Is(err, ErrNoSnapshot) {
		t.Fatalf("an unindexed commit: err = %v, want ErrNoSnapshot", err)
	}
	if _, err := FindCommitted(root, "HEAD"); err == nil {
		t.Fatal("a ref that is not a hex commit id must be refused")
	}
}

// TestReadPointerReadsOnlyASmallRegularFile: the pointer sits in the
// checkout, which a repository can ship, so a link or an oversized file
// reads as no pointer rather than being read without end.
func TestReadPointerReadsOnlyASmallRegularFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".graphlume")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, PointerFile)
	good := []byte(`{"dir":"/x"}`)
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadPointer(root); !ok {
		t.Fatal("a small regular pointer file was not read")
	}

	big := append([]byte(`{"dir":"/x","pad":"`), make([]byte, maxPointerBytes)...)
	for i := len(big) - maxPointerBytes; i < len(big); i++ {
		big[i] = 'a'
	}
	big = append(big, []byte(`"}`)...)
	if err := os.WriteFile(path, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadPointer(root); ok {
		t.Fatal("an oversized pointer file was read")
	}

	target := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(target, good, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadPointer(root); ok {
		t.Fatal("a pointer that is a symlink was followed")
	}
}

// The index nearest to HEAD is seeded, counted in files that differ: a live
// one of another checkout when it is nearer than the committed one, and the
// committed one when they are equally near.
func TestSeedTakesTheNearestIndex(t *testing.T) {
	testBase(t)
	key := machine(t, "machine-one")
	root, commits := newRepo(t, 2)
	if err := os.WriteFile(filepath.Join(root, "g.txt"), []byte("g"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "g.txt")
	git(t, root, "commit", "-q", "-m", "g")
	head := git(t, root, "rev-parse", "HEAD")
	s, err := Open(root, "s", key)
	if err != nil {
		t.Fatal(err)
	}
	live := func(rev string) LiveIndex {
		l := LiveIndex{Root: t.TempDir()}
		builtIndex(t, l.path())
		db, err := store.Open(context.Background(), store.Options{Path: l.path()})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err := db.ExecWrite(context.Background(),
			`INSERT INTO index_runs (status, committed, started_unix, git_revision) VALUES ('ready', 1, 77, ?)`, rev); err != nil {
			t.Fatal(err)
		}
		return l
	}
	built := filepath.Join(t.TempDir(), "index.db")
	builtIndex(t, built)
	if err := s.CommitIndex(commits[1], "s", built); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		live     []LiveIndex
		want     string
		fromLive bool
	}{
		{"live nearer", []LiveIndex{live(commits[0]), live(head)}, head, true},
		{"equally near", []LiveIndex{live(commits[1])}, commits[1], false},
		{"live farther", []LiveIndex{live(commits[0])}, commits[1], false},
		{"unknown commit", []LiveIndex{live(strings.Repeat("ab", 20))}, commits[1], false},
	} {
		if err := os.RemoveAll(filepath.Join(root, ".graphlume")); err != nil {
			t.Fatal(err)
		}
		from, ok := s.Seed(root, head, tc.live...)
		p, _ := ReadPointer(root)
		if !ok || from != tc.want || (p.SeededCheckout != "") != tc.fromLive {
			t.Errorf("%s: seeded from %q (checkout %q), %v; want %s", tc.name, from, p.SeededCheckout, ok, tc.want)
		}
		if left, _ := filepath.Glob(filepath.Join(root, ".graphlume", ".seed-*")); len(left) > 0 {
			t.Errorf("%s: left %v", tc.name, left)
		}
	}
}

// Seed itself refuses a .graphlume that is a link, whatever its caller checked.
func TestSeedRefusesALinkedIndexDir(t *testing.T) {
	testBase(t)
	key := machine(t, "machine-one")
	root, commits := newRepo(t, 1)
	built := filepath.Join(t.TempDir(), "index.db")
	builtIndex(t, built)
	s, err := Open(root, "s", key)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CommitIndex(commits[0], "s", built); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".graphlume")); err != nil {
		t.Skip(err)
	}
	if from, ok := s.Seed(root, commits[0]); ok {
		t.Errorf("seeded %s through a link", from)
	}
	if left, _ := os.ReadDir(outside); len(left) > 0 {
		t.Errorf("wrote through the link: %v", left)
	}
}
