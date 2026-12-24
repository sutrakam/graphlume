package sharedstore

import (
	"path/filepath"
	"strings"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
)

// LockScope says where a project is in its repository, so that one file has
// one name in the locks of every worktree.
type LockScope struct {
	// Common is the git directory the worktrees share.
	Common string
	// Worktree is the top of this working tree.
	Worktree string
	// Prefix is the project's path below Worktree, "" at the top, else ending
	// in a slash.
	Prefix string
}

// LockScopeOf is the scope of the project at root. A project outside git has
// one of its own: its processes see each other's locks.
func LockScopeOf(root string) LockScope {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	top, common, ok := acquiregit.Worktree(root)
	if !ok {
		return LockScope{Common: root, Worktree: root}
	}
	s := LockScope{Common: common, Worktree: top}
	if rel, err := filepath.Rel(top, root); err == nil && rel != "." {
		s.Prefix = filepath.ToSlash(rel) + "/"
	}
	return s
}

// Paths are project paths as the locks name them.
func (s LockScope) Paths(rels []string) []string {
	out := make([]string, len(rels))
	for i, r := range rels {
		out[i] = s.Prefix + r
	}
	return out
}

// Project gives locks the project's own paths, leaving out what is outside
// it. A lock on a directory above the project covers all of it.
func (s LockScope) Project(locks []Lock) []Lock {
	if s.Prefix == "" {
		return locks
	}
	var out []Lock
	for _, k := range locks {
		if rel, ok := strings.CutPrefix(k.Path, s.Prefix); ok && rel != "" {
			k.Path = rel
		} else if k.overlaps(LockTarget{Path: s.Prefix}) {
			k.Path = "./"
		} else {
			continue
		}
		out = append(out, k)
	}
	return out
}
