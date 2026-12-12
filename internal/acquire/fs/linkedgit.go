package fs

import (
	"bytes"
	"io"
	"os"
)

// Linked checkouts (G4). A directory whose .git is a file, not a directory,
// is a checkout that borrows another repository's git dir: a linked worktree
// (`git worktree add`) or a submodule. Walking into one indexes the same code
// twice or another repository's code as ours, so the walk leaves it out. A
// submodule is walked when index.submodules is set; a linked worktree never
// is, as it is a second copy of this repository.

// linkedCheckout reports whether the directory rel (repo-relative, not the
// root) must not be walked into. It reads rel/.git through root, at most 512
// bytes.
func (w *Walker) linkedCheckout(root *os.Root, rel string) bool {
	f, err := openRegular(root, osRel(rel+"/.git"))
	if err != nil {
		return false // no .git, or a directory: an ordinary folder or a repo
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 512)
	n, _ := io.ReadFull(f, buf)
	if w.submodules && isSubmoduleGitFile(buf[:n]) {
		return false
	}
	return true
}

// isSubmoduleGitFile: the "gitdir:" line of a submodule names a directory
// under modules/; a linked worktree's names one under worktrees/.
func isSubmoduleGitFile(b []byte) bool {
	return bytes.Contains(b, []byte("/modules/"))
}
