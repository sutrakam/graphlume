package git

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// generous are limits no loaded machine misses, for the subtests that check
// what is found rather than when the check gives up.
var generous = siblingLimits{list: 30 * time.Second, diff: 30 * time.Second, max: MaxSiblingWorktrees}

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// siblingRepo makes a repository with a.go, c.go and svc/b.go committed on
// main, and returns its root.
func siblingRepo(t *testing.T) string {
	t.Helper()
	main := filepath.Join(t.TempDir(), "main")
	if err := os.Mkdir(main, 0o750); err != nil {
		t.Fatal(err)
	}
	gitRun(t, main, "init", "-q", "-b", "main")
	writeFile(t, main, "a.go", "package a\n")
	writeFile(t, main, "c.go", "package a\n")
	writeFile(t, main, "svc/b.go", "package svc\n")
	gitRun(t, main, "add", ".")
	gitRun(t, main, "commit", "-qm", "one")
	return main
}

// gitDirState is every file under dir with its size and modification time.
func gitDirState(t *testing.T, dir string) map[string]string {
	t.Helper()
	state := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		state[p] = fmt.Sprintf("%d %d", fi.Size(), fi.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestSiblingWorktreeOverlapAndTimeout(t *testing.T) {
	ctx := context.Background()

	t.Run("overlap", func(t *testing.T) {
		main := siblingRepo(t)
		side := filepath.Join(t.TempDir(), "side")
		gitRun(t, main, "worktree", "add", "-q", "-b", "side", side)
		writeFile(t, side, "a.go", "package a\n\nfunc A() {}\n") // unstaged
		writeFile(t, side, "svc/b.go", "package svc\n\nfunc B() {}\n")
		gitRun(t, side, "add", "svc/b.go") // staged
		writeFile(t, side, "new.go", "package a\n")

		before := gitDirState(t, filepath.Join(main, ".git"))
		edits := siblingEdits(ctx, main, generous, readOnlyGit)
		if after := gitDirState(t, filepath.Join(main, ".git")); !reflect.DeepEqual(before, after) {
			t.Fatal("the check wrote under .git")
		}
		if edits.Skipped != "" || edits.Checked != 1 {
			t.Fatalf("checked %d, skipped %q; want 1 sibling checked, nothing skipped", edits.Checked, edits.Skipped)
		}
		head, err := RevParse(ctx, side, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		got := edits.Overlap([]string{"c.go", "svc/b.go", "a.go", "a.go", "new.go"})
		sib := SiblingWorktree{Path: realPath(side), Branch: "side", Head: head}
		want := []SiblingOverlap{
			{File: "a.go", Siblings: []SiblingWorktree{sib}},
			{File: "svc/b.go", Siblings: []SiblingWorktree{sib}},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Overlap =\n%+v\nwant\n%+v", got, want)
		}
		if line := got[0].Advisory(); !strings.Contains(line, "a.go") || !strings.Contains(line, realPath(side)) || !strings.Contains(line, "branch side") {
			t.Fatalf("advisory %q does not name the file, the sibling path and its branch", line)
		}

		// From a project root below the repository top, paths are relative
		// to that root and changes outside it are not reported.
		sub := siblingEdits(ctx, filepath.Join(main, "svc"), generous, readOnlyGit)
		if got := sub.Overlap([]string{"b.go", "a.go", "../a.go"}); len(got) != 1 || got[0].File != "b.go" {
			t.Fatalf("Overlap from svc/ = %+v, want b.go only", got)
		}

		// From the sibling's side, the main worktree has no edits.
		if got := siblingEdits(ctx, side, generous, readOnlyGit).Overlap([]string{"a.go"}); len(got) != 0 {
			t.Fatalf("Overlap from the sibling = %+v, want none", got)
		}
	})

	t.Run("deadline", func(t *testing.T) {
		main := siblingRepo(t)
		slow := filepath.Join(t.TempDir(), "slow")
		fast := filepath.Join(t.TempDir(), "fast")
		gitRun(t, main, "worktree", "add", "-q", "-b", "slow", slow)
		gitRun(t, main, "worktree", "add", "-q", "-b", "fast", fast)
		lim := siblingLimits{list: 100 * time.Millisecond, diff: 150 * time.Millisecond, max: MaxSiblingWorktrees}
		hang := func(ctx context.Context) ([]byte, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}

		// A listing that never answers: nothing is claimed, and the check
		// says it was skipped.
		start := time.Now()
		edits := siblingEdits(ctx, main, lim, func(ctx context.Context, _ string, _ ...string) ([]byte, error) { return hang(ctx) })
		if el := time.Since(start); el > lim.list+2*time.Second {
			t.Fatalf("a hung listing held the check for %s", el)
		}
		if !strings.Contains(edits.Skipped, "listing worktrees did not finish") || edits.Checked != 0 {
			t.Fatalf("hung listing: checked %d, skipped %q", edits.Checked, edits.Skipped)
		}

		// One sibling's diff never answers: the other's edits are still
		// reported, and the slow one is named as not checked.
		list, err := readOnlyGit(ctx, main, "worktree", "list", "--porcelain", "-z")
		if err != nil {
			t.Fatal(err)
		}
		var calls atomic.Int32
		start = time.Now()
		edits = siblingEdits(ctx, main, lim, func(ctx context.Context, dir string, args ...string) ([]byte, error) {
			calls.Add(1)
			switch {
			case args[0] == "worktree":
				return list, nil
			case realPath(dir) == realPath(slow):
				return hang(ctx)
			}
			return []byte("a.go\x00"), nil
		})
		if el := time.Since(start); el > lim.diff+2*time.Second {
			t.Fatalf("a hung diff held the check for %s", el)
		}
		if edits.Checked != 1 || !strings.Contains(edits.Skipped, "1 sibling worktree(s) did not answer within") {
			t.Fatalf("hung diff: checked %d, skipped %q", edits.Checked, edits.Skipped)
		}
		if got := edits.Overlap([]string{"a.go"}); len(got) != 1 || len(got[0].Siblings) != 1 || got[0].Siblings[0].Branch != "fast" {
			t.Fatalf("Overlap = %+v, want a.go in fast only", got)
		}
		if n := calls.Load(); n != 3 {
			t.Fatalf("%d git calls, want one listing and one diff per sibling", n)
		}
	})

	t.Run("cap", func(t *testing.T) {
		main := siblingRepo(t)
		var list strings.Builder
		fmt.Fprintf(&list, "worktree %s\x00HEAD %s\x00branch refs/heads/main\x00\x00", main, strings.Repeat("a", 40))
		for i := range MaxSiblingWorktrees + 2 {
			dir := filepath.Join(t.TempDir(), fmt.Sprintf("wt%02d", i))
			if err := os.Mkdir(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&list, "worktree %s\x00HEAD %s\x00branch refs/heads/b%02d\x00\x00", dir, strings.Repeat("b", 40), i)
		}
		var diffs atomic.Int32
		edits := siblingEdits(ctx, main, generous, func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[0] == "worktree" {
				return []byte(list.String()), nil
			}
			diffs.Add(1)
			return []byte("a.go\x00"), nil
		})
		if diffs.Load() != MaxSiblingWorktrees || edits.Checked != MaxSiblingWorktrees {
			t.Fatalf("diffed %d, checked %d; want %d", diffs.Load(), edits.Checked, MaxSiblingWorktrees)
		}
		if !strings.Contains(edits.Skipped, "2 sibling worktree(s) beyond the first 10 were not checked") {
			t.Fatalf("skipped %q does not say two siblings were over the cap", edits.Skipped)
		}
	})

	t.Run("detached_head", func(t *testing.T) {
		main := siblingRepo(t)
		head, err := RevParse(ctx, main, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		det := filepath.Join(t.TempDir(), "det")
		gitRun(t, main, "worktree", "add", "-q", "--detach", det, "HEAD")
		writeFile(t, det, "c.go", "package a\n\nfunc C() {}\n")

		got := siblingEdits(ctx, main, generous, readOnlyGit).Overlap([]string{"c.go"})
		want := []SiblingOverlap{{File: "c.go", Siblings: []SiblingWorktree{{Path: realPath(det), Detached: true, Head: head}}}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Overlap =\n%+v\nwant\n%+v", got, want)
		}
		if line := got[0].Advisory(); !strings.Contains(line, "detached HEAD at "+head[:12]) {
			t.Fatalf("advisory %q does not say the sibling is detached", line)
		}

		// Checked from the detached worktree itself: the main worktree is
		// its sibling and has no edits.
		edits := siblingEdits(ctx, det, generous, readOnlyGit)
		if edits.Checked != 1 || edits.Skipped != "" || len(edits.Overlap([]string{"c.go"})) != 0 {
			t.Fatalf("from the detached worktree: checked %d, skipped %q", edits.Checked, edits.Skipped)
		}
	})

	t.Run("bare_repo", func(t *testing.T) {
		src := siblingRepo(t)
		bare := filepath.Join(t.TempDir(), "repo.git")
		gitRun(t, filepath.Dir(bare), "clone", "-q", "--bare", src, bare)
		one := filepath.Join(t.TempDir(), "one")
		two := filepath.Join(t.TempDir(), "two")
		gitRun(t, bare, "worktree", "add", "-q", "-b", "one", one)
		gitRun(t, bare, "worktree", "add", "-q", "-b", "two", two)
		writeFile(t, two, "a.go", "package a\n\nfunc A() {}\n")

		edits := siblingEdits(ctx, one, generous, readOnlyGit)
		if edits.Checked != 1 || edits.Skipped != "" {
			t.Fatalf("checked %d, skipped %q; want only the other linked worktree checked", edits.Checked, edits.Skipped)
		}
		if got := edits.Overlap([]string{"a.go"}); len(got) != 1 || got[0].Siblings[0].Branch != "two" {
			t.Fatalf("Overlap = %+v, want a.go in two", got)
		}

		// The bare repository itself has no working tree to compare.
		if got := siblingEdits(ctx, bare, generous, readOnlyGit); got.Checked != 0 || got.Skipped != "" {
			t.Fatalf("from the bare repository: %+v, want nothing checked and nothing skipped", got)
		}
		if got := SiblingWorktreeEdits(ctx, bare); got.Checked != 0 || got.Skipped != "" {
			t.Fatalf("SiblingWorktreeEdits on the bare repository = %+v", got)
		}
	})

	t.Run("missing_sibling", func(t *testing.T) {
		main := siblingRepo(t)
		gone := filepath.Join(t.TempDir(), "gone")
		live := filepath.Join(t.TempDir(), "live")
		gitRun(t, main, "worktree", "add", "-q", "-b", "gone", gone)
		gitRun(t, main, "worktree", "add", "-q", "-b", "live", live)
		writeFile(t, live, "a.go", "package a\n\nfunc A() {}\n")
		if err := os.RemoveAll(gone); err != nil {
			t.Fatal(err)
		}

		edits := siblingEdits(ctx, main, generous, readOnlyGit)
		if edits.Checked != 1 || edits.Skipped != "" {
			t.Fatalf("checked %d, skipped %q; want the live sibling checked and the missing one passed over", edits.Checked, edits.Skipped)
		}
		if got := edits.Overlap([]string{"a.go"}); len(got) != 1 || got[0].Siblings[0].Branch != "live" {
			t.Fatalf("Overlap = %+v, want a.go in live", got)
		}
	})

	t.Run("single_worktree_runs_no_git", func(t *testing.T) {
		main := siblingRepo(t)
		if hasLinkedWorktrees(main) {
			t.Fatal("a repository with one working tree was seen as having siblings")
		}
		if got := SiblingWorktreeEdits(ctx, main); got.Checked != 0 || got.Skipped != "" || got.Overlap([]string{"a.go"}) != nil {
			t.Fatalf("SiblingWorktreeEdits = %+v, want the zero value", got)
		}
		gitRun(t, main, "worktree", "add", "-q", "-b", "x", filepath.Join(t.TempDir(), "x"))
		if !hasLinkedWorktrees(main) || !hasLinkedWorktrees(filepath.Join(main, "svc")) {
			t.Fatal("a repository with a linked worktree was not seen as having siblings")
		}
	})
}

// A repository with 50 worktrees took git 200 ms to list, so a limit of 150 ms
// left the check out of every answer there.
func TestSiblingDeadlinesOutlastABusyListing(t *testing.T) {
	const busy = 400 * time.Millisecond
	if SiblingListDeadline <= busy || SiblingDiffDeadline <= busy {
		t.Errorf("deadlines %s and %s; want both above %s", SiblingListDeadline, SiblingDiffDeadline, busy)
	}
	if SiblingListDeadline+SiblingDiffDeadline > 3*time.Second {
		t.Errorf("a hung git can hold an answer for %s", SiblingListDeadline+SiblingDiffDeadline)
	}
}

func TestParseWorktreeList(t *testing.T) {
	out := []byte("worktree /r/main\x00HEAD " + strings.Repeat("a", 40) + "\x00branch refs/heads/main\x00\x00" +
		"worktree /r/bare.git\x00bare\x00\x00" +
		"worktree /r/det\x00HEAD " + strings.Repeat("b", 40) + "\x00detached\x00locked\x00\x00" +
		"worktree /r/gone\x00HEAD " + strings.Repeat("c", 40) + "\x00branch refs/heads/feat/x\x00prunable gitdir file points to non-existent location\x00\x00")
	got := parseWorktreeList(out)
	want := []worktreeEntry{
		{SiblingWorktree: SiblingWorktree{Path: filepath.FromSlash("/r/main"), Branch: "main", Head: strings.Repeat("a", 40)}},
		{SiblingWorktree: SiblingWorktree{Path: filepath.FromSlash("/r/bare.git")}, bare: true},
		{SiblingWorktree: SiblingWorktree{Path: filepath.FromSlash("/r/det"), Detached: true, Head: strings.Repeat("b", 40)}},
		{SiblingWorktree: SiblingWorktree{Path: filepath.FromSlash("/r/gone"), Branch: "feat/x", Head: strings.Repeat("c", 40)}, prunable: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseWorktreeList =\n%+v\nwant\n%+v", got, want)
	}
}

func FuzzParseWorktreeList(f *testing.F) {
	f.Add([]byte("worktree /a\x00HEAD x\x00branch refs/heads/m\x00\x00worktree /b\x00bare\x00\x00"))
	f.Add([]byte("HEAD x\x00\x00detached\x00"))
	f.Fuzz(func(t *testing.T, in []byte) {
		for _, e := range parseWorktreeList(in) {
			if e.Path == "" {
				t.Fatalf("empty path from %q", in)
			}
		}
	})
}
