package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	headA = "a2dbf38767bd469088e94ee97a761b92deddefc8"
	headB = "0f3c1d2e4b5a69788796a5b4c3d2e1f00f1e2d3c"
)

// writeTree writes files under root, creating their directories.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// HEAD is read from the files git keeps it in, so a machine with no git
// executable at all (an empty PATH) still knows which commit it is on: a
// branch as a loose ref or packed away, a detached HEAD, a symbolic ref
// pointing at another, and a linked worktree whose .git file names its git
// directory, absolutely or relatively, with the branches in the common
// directory. A repository with no commits and a directory outside any
// repository are "", not errors. A layout the files cannot settle is an
// error that says the git binary was needed, never a guess.
func TestResolveHeadSHAWithoutGitBinary(t *testing.T) {
	t.Setenv("PATH", "")
	if gitBinary() != "" {
		t.Fatal("a git executable is still found with an empty PATH")
	}
	ctx := context.Background()

	mainRepo := func(t *testing.T, files map[string]string) string {
		t.Helper()
		root := t.TempDir()
		all := map[string]string{".git/config": "[core]\n\trepositoryformatversion = 0\n"}
		for k, v := range files {
			all[".git/"+k] = v
		}
		writeTree(t, root, all)
		return root
	}

	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"loose branch", map[string]string{"HEAD": "ref: refs/heads/main\n", "refs/heads/main": headA + "\n"}, headA},
		{"packed branch", map[string]string{
			"HEAD":        "ref: refs/heads/main\n",
			"packed-refs": "# pack-refs with: peeled fully-peeled sorted \n" + headB + " refs/heads/dev\n" + headA + " refs/heads/main\n^" + headB + "\n",
		}, headA},
		{"loose ref newer than its packed entry", map[string]string{
			"HEAD":            "ref: refs/heads/main\n",
			"refs/heads/main": headB + "\n",
			"packed-refs":     headA + " refs/heads/main\n",
		}, headB},
		{"detached", map[string]string{"HEAD": headB + "\n"}, headB},
		{"symbolic ref to a branch", map[string]string{
			"HEAD": "ref: refs/heads/alias\n", "refs/heads/alias": "ref: refs/heads/main\n", "refs/heads/main": headA + "\n",
		}, headA},
		{"no commits yet", map[string]string{"HEAD": "ref: refs/heads/main\n"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := mainRepo(t, c.files)
			got, err := ResolveHeadSHA(ctx, root)
			if err != nil || got != c.want {
				t.Fatalf("ResolveHeadSHA = %q, %v; want %q", got, err, c.want)
			}
			// From a subdirectory too: the repository is found upward.
			sub := filepath.Join(root, "pkg", "deep")
			if err := os.MkdirAll(sub, 0o750); err != nil {
				t.Fatal(err)
			}
			if got, err := ResolveHeadSHA(ctx, sub); err != nil || got != c.want {
				t.Fatalf("from a subdirectory: %q, %v; want %q", got, err, c.want)
			}
		})
	}

	// A linked worktree: .git is a file naming the worktree's git directory,
	// which holds HEAD; the branch it names lives in the common directory,
	// loose or packed.
	for _, rel := range []bool{false, true} {
		for _, packed := range []bool{false, true} {
			name := map[bool]string{false: "absolute gitdir", true: "relative gitdir"}[rel] + ", " +
				map[bool]string{false: "loose branch", true: "packed branch"}[packed]
			t.Run("linked worktree, "+name, func(t *testing.T) {
				base := t.TempDir()
				files := map[string]string{
					"main/.git/HEAD":                   "ref: refs/heads/main\n",
					"main/.git/refs/heads/main":        headB + "\n",
					"main/.git/worktrees/wt/HEAD":      "ref: refs/heads/side\n",
					"main/.git/worktrees/wt/commondir": "../..\n",
				}
				if packed {
					files["main/.git/packed-refs"] = headA + " refs/heads/side\n"
				} else {
					files["main/.git/refs/heads/side"] = headA + "\n"
				}
				gitdir := filepath.Join(base, "main", ".git", "worktrees", "wt")
				if rel {
					gitdir = "../main/.git/worktrees/wt"
				}
				files["wt/.git"] = "gitdir: " + gitdir + "\n"
				writeTree(t, base, files)

				got, err := ResolveHeadSHA(ctx, filepath.Join(base, "wt"))
				if err != nil || got != headA {
					t.Fatalf("worktree HEAD = %q, %v; want %q (the main checkout is on %s)", got, err, headA, headB)
				}
				if got, err := ResolveHeadSHA(ctx, filepath.Join(base, "main")); err != nil || got != headB {
					t.Fatalf("main checkout HEAD = %q, %v; want %q", got, err, headB)
				}
			})
		}
	}

	t.Run("not a repository", func(t *testing.T) {
		if got, err := ResolveHeadSHA(ctx, t.TempDir()); err != nil || got != "" {
			t.Fatalf("ResolveHeadSHA = %q, %v; want \"\", nil", got, err)
		}
	})

	// The reftable format keeps no ref files the reader understands: only
	// `git rev-parse` can answer, and without the binary the answer is an
	// error that says so.
	t.Run("reftable layout", func(t *testing.T) {
		root := mainRepo(t, map[string]string{"HEAD": "ref: refs/heads/.invalid\n", "reftable/tables.list": "0x01.ref\n"})
		got, err := ResolveHeadSHA(ctx, root)
		if err == nil || got != "" || !strings.Contains(err.Error(), "no git executable") {
			t.Fatalf("ResolveHeadSHA = %q, %v; want an error naming the missing git executable", got, err)
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		root := mainRepo(t, map[string]string{"HEAD": headA + "\n"})
		if _, err := ResolveHeadSHA(cctx, root); err == nil {
			t.Fatal("a cancelled context resolved HEAD")
		}
	})
}

// `git rev-parse` is asked only when the files cannot settle HEAD, and its
// answer is the one returned.
func TestResolveHeadSHAFallsBackToRevParse(t *testing.T) {
	ctx := context.Background()
	asked := 0
	saved := revParseHead
	revParseHead = func(_ context.Context, root string) (string, error) {
		asked++
		return headB, nil
	}
	t.Cleanup(func() { revParseHead = saved })

	loose := t.TempDir()
	writeTree(t, loose, map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".git/refs/heads/main": headA + "\n"})
	if got, err := ResolveHeadSHA(ctx, loose); err != nil || got != headA || asked != 0 {
		t.Fatalf("loose ref: %q, %v, rev-parse asked %d time(s); want %q and none", got, err, asked, headA)
	}

	reftable := t.TempDir()
	writeTree(t, reftable, map[string]string{".git/HEAD": "ref: refs/heads/.invalid\n", ".git/reftable/tables.list": "0x01.ref\n"})
	if got, err := ResolveHeadSHA(ctx, reftable); err != nil || got != headB || asked != 1 {
		t.Fatalf("reftable: %q, %v, rev-parse asked %d time(s); want %q and once", got, err, asked, headB)
	}
}
