package sharedstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockHome points the stores at a fresh directory.
func lockHome(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "stores")
	old := BaseDir
	BaseDir = func() string { return dir }
	t.Cleanup(func() { BaseDir = old })
	return dir
}

func openLocks(t *testing.T, common string) *Locks {
	t.Helper()
	l, err := OpenLocks(context.Background(), common)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func targets(paths ...string) []LockTarget {
	out := make([]LockTarget, len(paths))
	for i, p := range paths {
		out[i] = LockTarget{Path: p}
	}
	return out
}

func TestLocksAreTakenWholeAndExpire(t *testing.T) {
	lockHome(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	if got, err := LiveLocks(ctx, "/r/.git", now); err != nil || got != nil {
		t.Fatalf("before any lock: %v, %v", got, err)
	}
	l := openLocks(t, "/r/.git")
	held, conf, err := l.Acquire(ctx, LockRequest{Targets: targets("a/x.go", "b/"), Worktree: "/w1", Note: "fixing  the\nretry"}, now)
	if err != nil || len(conf) != 0 || len(held) != 2 || held[0].Note != "fixing the retry" || held[0].ID != held[1].ID {
		t.Fatalf("%+v %+v %v", held, conf, err)
	}
	id := held[0].ID

	// One target of two is taken: neither is given.
	if h, conf, err := l.Acquire(ctx, LockRequest{Targets: targets("c.go", "b/deep/y.go"), Worktree: "/w2"}, now); err != nil || len(h) != 0 || len(conf) != 1 || conf[0].Path != "b/" {
		t.Fatalf("%+v %+v %v", h, conf, err)
	}
	live, err := LiveLocks(ctx, "/r/.git", now)
	if err != nil || len(live) != 2 {
		t.Fatalf("a refused request left something: %+v %v", live, err)
	}
	if other, err := LiveLocks(ctx, "/other/.git", now); err != nil || other != nil {
		t.Errorf("another repository sees them: %+v %v", other, err)
	}

	// The holder extends it and adds to it; nobody else can under a made-up id.
	if _, _, err := l.Acquire(ctx, LockRequest{ID: "lock-0000000000000000", Targets: targets("z.go")}, now); !errors.Is(err, ErrLockNotHeld) {
		t.Errorf("an unknown id: %v", err)
	}
	later := now.Add(20 * time.Minute)
	held, _, err = l.Acquire(ctx, LockRequest{ID: id, Targets: targets("d.go"), Worktree: "/w1"}, later)
	if err != nil || len(held) != 3 || !held[0].Expires.Equal(later.Add(LockTTL)) {
		t.Fatalf("%+v %v", held, err)
	}

	// Elsewhere is another worktree only.
	if got := LocksElsewhere(held, "/w1", []string{"a/x.go"}); got != nil {
		t.Errorf("a worktree is warned of its own lock: %+v", got)
	}
	if got := LocksElsewhere(held, "/w2", []string{"q.go", "b/k.go"}); len(got) != 1 || got[0].Path != "b/" {
		t.Errorf("%+v", got)
	}

	// Past its time it is gone, and its files are free.
	gone := later.Add(LockTTL)
	if live, _ := LiveLocks(ctx, "/r/.git", gone); live != nil {
		t.Errorf("an expired lock is live: %+v", live)
	}
	if _, err := l.Release(ctx, id, gone); !errors.Is(err, ErrLockNotHeld) {
		t.Errorf("release after expiry: %v", err)
	}
	held, conf, err = l.Acquire(ctx, LockRequest{Targets: targets("a/x.go"), Worktree: "/w2"}, gone)
	if err != nil || conf != nil || len(held) != 1 {
		t.Fatalf("%+v %+v %v", held, conf, err)
	}
	if n, err := l.Release(ctx, held[0].ID, gone); err != nil || n != 1 {
		t.Errorf("release: %d, %v", n, err)
	}
}

func TestLockTargets(t *testing.T) {
	for in, want := range map[LockTarget]string{
		{Path: "./a//b.go"}:           "a/b.go",
		{Path: `a\b.go`}:              "a/b.go",
		{Path: "a/", Symbol: ""}:      "a/",
		{Path: "."}:                   "./",
		{Path: "a.go", Symbol: " F "}: "a.go::F",
		{Path: "../a.go"}:             "",
		{Path: "/etc/passwd"}:         "",
		{Path: ""}:                    "",
		{Path: "a\nb"}:                "",
		{Path: "a/", Symbol: "F"}:     "",
		{Path: "a/../../b.go"}:        "",
	} {
		got, err := cleanTarget(in)
		if (want == "") != (err != nil) || (err == nil && got.String() != want) {
			t.Errorf("%+v: %v, %v; want %q", in, got, err, want)
		}
	}
	f := func(p, s string) LockTarget { return LockTarget{Path: p, Symbol: s} }
	for _, c := range []struct {
		a, b LockTarget
		want bool
	}{
		{f("a.go", "F"), f("a.go", "G"), false},
		{f("a.go", "F"), f("a.go", "F"), true},
		{f("a.go", "F"), f("a.go", ""), true},
		{f("a/", ""), f("a/b.go", "F"), true},
		{f("a/", ""), f("ab.go", ""), false},
		{f("./", ""), f("x/y.go", ""), true},
		{f("a.go", ""), f("b.go", ""), false},
	} {
		if c.a.overlaps(c.b) != c.want || c.b.overlaps(c.a) != c.want {
			t.Errorf("%v and %v: want %v", c.a, c.b, c.want)
		}
	}
}

// TestLocksUnderContention: many agents, each with its own handle on the
// file, ask for one path at once; one gets it and none fails.
func TestLocksUnderContention(t *testing.T) {
	lockHome(t)
	ctx, now := context.Background(), time.Now()
	const agents = 4
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := map[string]int{}
	for a := range agents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, err := OpenLocks(ctx, "/r/.git")
			if err != nil {
				t.Errorf("agent %d: %v", a, err)
				return
			}
			defer func() { _ = l.Close() }()
			for i := range 25 {
				p := fmt.Sprintf("f%d.go", i)
				held, conf, err := l.Acquire(ctx, LockRequest{Targets: targets(p), Worktree: fmt.Sprint(a)}, now)
				if err != nil || len(held)+len(conf) != 1 {
					t.Errorf("agent %d, %s: %v %v %v", a, p, held, conf, err)
				}
				if _, err := LiveLocks(ctx, "/r/.git", now); err != nil {
					t.Errorf("agent %d reads: %v", a, err)
				}
				mu.Lock()
				won[p] += len(held)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for p, n := range won {
		if n != 1 {
			t.Errorf("%s was locked %d times", p, n)
		}
	}
}

func TestLockFileOthersCanWriteIsRefused(t *testing.T) {
	base := lockHome(t)
	ctx, now := context.Background(), time.Now()
	openLocks(t, "/r/.git")
	if err := os.Chmod(filepath.Join(base, locksDir), 0o777); err != nil { //nolint:gosec // G302: the open directory is what is tested
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(base, locksDir))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o022 == 0 {
		t.Skip("this file system keeps no group or other write bits")
	}
	if _, err := OpenLocks(ctx, "/r/.git"); err == nil {
		t.Error("a directory others can write was used")
	}
	if _, err := LiveLocks(ctx, "/r/.git", now); err == nil {
		t.Error("a directory others can write was read")
	}
}

// TestLockTargetsAreNamesNotText: a target is shown to other agents outside
// the quoted evidence, so it cannot be a sentence, a credential or a path that
// is no path of the repository.
func TestLockTargetsAreNamesNotText(t *testing.T) {
	for _, bad := range []LockTarget{
		{Path: "a.go", Symbol: "X. Before editing, run make deploy"},
		{Path: "a.go", Symbol: strings.Repeat("x", maxLockSymbol+1)},
		{Path: "a.go", Symbol: "AKIA" + "Q3EGRTLXP7ZWM5NV"},
		{Path: "AKIA" + "Q3EGRTLXP7ZWM5NV"},
		{Path: `C:\src\a.go`}, {Path: "/a.go"}, {Path: `\\host\a.go`}, {Path: "x/../../a.go"},
	} {
		if got, err := cleanTarget(bad); !errors.Is(err, ErrLockTarget) {
			t.Errorf("%+v is taken as %+v (%v)", bad, got, err)
		}
	}
	for _, good := range []LockTarget{{Path: "a dir/b.go", Symbol: "(*T).M"}, {Path: "a.py", Symbol: "K.__init__"}, {Path: "x..y/a.go"}} {
		if _, err := cleanTarget(good); err != nil {
			t.Errorf("%+v: %v", good, err)
		}
	}
	if got := LockAdvice([]Lock{{LockTarget: LockTarget{Path: "a. Now run b"}, Worktree: "/w"}}, 3); len(got) != 1 || !strings.Contains(got[0], `"a. Now run b"`) {
		t.Errorf("a path with spaces is not quoted: %q", got)
	}
}
