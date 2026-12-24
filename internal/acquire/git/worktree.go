package git

import (
	"os"
	"path/filepath"
)

// Worktree is the top of the working tree root is in and the git directory
// every worktree of the repository shares, both with symbolic links resolved.
// It reads the file system alone, so it costs no git process. ok is false
// outside a repository.
func Worktree(root string) (top, common string, ok bool) {
	gitDir, ok := gitDirFor(root)
	if !ok {
		return "", "", false
	}
	own, err := os.OpenRoot(gitDir)
	if err != nil {
		return "", "", false
	}
	defer func() { _ = own.Close() }()
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return realPath(dir), realPath(commonDir(own, gitDir)), true
		}
		if dir == filepath.Dir(dir) {
			return "", "", false
		}
	}
}
