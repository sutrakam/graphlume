package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"
)

// OperationInProgress reports whether a multi-step git operation is in progress
// in the work tree at root, returning the operation name and true when any of
// rebase-merge, rebase-apply, MERGE_HEAD, CHERRY_PICK_HEAD, REVERT_HEAD,
// sequencer/, or BISECT_LOG exists in the resolved git directory.
func OperationInProgress(root string) (op string, ok bool) {
	gitDir, found := resolveGitDir(root)
	if !found {
		return "", false
	}
	markers := []struct {
		name string
		op   string
	}{
		{"rebase-merge", "rebase"},
		{"rebase-apply", "rebase"},
		{"MERGE_HEAD", "merge"},
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"REVERT_HEAD", "revert"},
		{"sequencer", "sequencer"},
		{"BISECT_LOG", "bisect"},
	}
	for _, m := range markers {
		if _, err := os.Stat(filepath.Join(gitDir, m.name)); err == nil { //nolint:gosec // the work tree's own git directory
			return m.op, true
		}
	}
	return "", false
}

func resolveGitDir(root string) (string, bool) {
	if strings.TrimSpace(root) == "" {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := gitexec.Command(ctx, root, "rev-parse", "--git-dir")
	if out, err := cmd.Output(); err == nil {
		dir := strings.TrimSpace(string(out))
		if dir != "" {
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(root, dir)
			}
			return filepath.Clean(dir), true
		}
	}
	return gitDirFor(root)
}
