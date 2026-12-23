package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// StateMark is a short token for where the repository containing dir stands:
// the commit HEAD names plus the size and modification time of the index file.
// Two calls return the same token while neither HEAD nor the index moved, and
// a `stash`, `reset --hard`, checkout or commit changes it. It reads a few
// small files and runs no git process in the usual layouts.
//
// A directory outside any repository gives "" and a nil error: nothing to
// compare. The index part is a stat, not a content hash, so it is cheap enough
// to take on every tool call.
func StateMark(ctx context.Context, dir string) (string, error) {
	head, err := ResolveHeadSHA(ctx, dir)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("git: resolve %q: %w", dir, err)
	}
	gitDir, ok := gitDirFor(abs)
	if !ok {
		return "", nil
	}
	idx := "-"
	if fi, err := os.Stat(filepath.Join(gitDir, "index")); err == nil { //nolint:gosec // G703: the index file of the git directory this checkout resolves to; only stat'ed
		idx = fmt.Sprintf("%d:%d", fi.Size(), fi.ModTime().UnixNano())
	}
	return head + "/" + idx, nil
}
