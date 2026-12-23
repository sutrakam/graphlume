package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// refuseWriteOutOfRepository refuses to write path when it is inside a
// repository and the file, or the directory it would be created in, is a
// link that leads out of that repository.
//
// A repository can commit any file GraphLume writes into it (.mcp.json,
// .cursor/mcp.json, .gitignore, .claudeignore, AGENTS.md, a workspace file) as
// a symbolic link to a file of the user's, ../../.zshrc say, or commit the
// directory holding it as a link. Writing through such a link would change a
// file outside the checkout. A link that stays inside the repository is
// followed, as before.
//
// Files outside any repository are the user's own configuration (~/.claude.json,
// ~/.cursor/mcp.json); a link there was made by the user, often to a dotfiles
// directory, and is followed. The home directory is never taken for a
// repository, even when it has a .git, for the same reason. Files under the
// repository's own .git are not repository content (a checkout cannot write
// them), so a link there, which the user made, is followed too.
func refuseWriteOutOfRepository(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	root := enclosingRepository(filepath.Dir(abs))
	if root == "" {
		return nil
	}
	if rel, err := filepath.Rel(root, abs); err == nil &&
		(rel == ".git" || strings.HasPrefix(rel, ".git"+string(filepath.Separator))) {
		return nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	// The file when it exists, else the nearest directory above it that
	// does: that is where the write would land.
	for p := abs; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			if filepath.Dir(p) == p {
				return nil
			}
			continue
		}
		at, err := filepath.EvalSymlinks(p)
		if err != nil {
			return fmt.Errorf("%s: %w; nothing was written", path, err)
		}
		if rel, err := filepath.Rel(realRoot, at); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%s leads outside the repository (to %s) through a symbolic link; GraphLume does not write "+
				"through a link out of the repository it is set up in, so nothing was written. Remove the link, or replace it with a file", path, at)
		}
		return nil
	}
}

// enclosingRepository is the nearest directory at or above dir, below the
// home directory, that holds .git or a real .graphlume directory, or "". The
// walk is lexical, so a linked directory on the way is judged by where it
// sits in the checkout, not by where it points.
func enclosingRepository(dir string) string {
	home, _ := os.UserHomeDir()
	if home != "" {
		home = filepath.Clean(home)
	}
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if home != "" && d == home {
			return ""
		}
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if fi, err := os.Lstat(filepath.Join(d, IndexDir)); err == nil && fi.IsDir() {
			return d
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}
