package fs

import (
	"testing"
)

// A directory whose .git is a file is a linked worktree or a submodule: it
// belongs to another checkout, so it is not walked into. A submodule is
// walked when index.submodules is set; a linked worktree never is.
func TestNestedWorktreeSkipped(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"main.go":            "package main\n",
		"wt/.git":            "gitdir: /repo/.git/worktrees/wt\n",
		"wt/copy.go":         "package wt\n",
		"deep/wt2/.git":      "gitdir: /repo/.git/worktrees/wt2\n",
		"deep/wt2/copy.go":   "package wt2\n",
		"deep/keep/keep.go":  "package keep\n",
		"realrepo/.git/HEAD": "ref: refs/heads/main\n",
		"realrepo/r.go":      "package r\n",
	})
	for _, submodules := range []bool{false, true} {
		cfg := minimalCfg()
		cfg.Submodules = submodules
		got := walkTree(t, root, cfg)
		for _, p := range []string{"wt/copy.go", "deep/wt2/copy.go"} {
			if _, ok := lookup(got, p); ok {
				t.Errorf("submodules=%v: %s from a linked worktree was walked", submodules, p)
			}
		}
		for _, p := range []string{"main.go", "deep/keep/keep.go", "realrepo/r.go"} {
			if _, ok := lookup(got, p); !ok {
				t.Errorf("submodules=%v: %s was not walked", submodules, p)
			}
		}
	}
}

func TestSubmoduleOptIn(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"main.go":         "package main\n",
		"vendor/sub/.git": "gitdir: ../../.git/modules/sub\n",
		"vendor/sub/s.go": "package sub\n",
	})
	if _, ok := lookup(walkTree(t, root, minimalCfg()), "vendor/sub/s.go"); ok {
		t.Error("a submodule was walked without index.submodules")
	}
	cfg := minimalCfg()
	cfg.Submodules = true
	if _, ok := lookup(walkTree(t, root, cfg), "vendor/sub/s.go"); !ok {
		t.Error("index.submodules: true did not admit the submodule")
	}
}
