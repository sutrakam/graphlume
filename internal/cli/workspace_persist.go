package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// workspaceFile remembers the workspace `init --workspace` chose, so every
// later command that walks the repository scopes the same way.
const workspaceFile = "workspace"

// workspaceName is what a remembered name may be: a workspaces: key or a
// repository-relative directory. applyWorkspace still checks it fully.
var workspaceName = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)

func persistWorkspace(root, name string) error {
	p := filepath.Join(root, IndexDir, workspaceFile)
	name = strings.TrimSpace(name)
	if name == "" {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if !workspaceName.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("--workspace %q: not a workspace name or a directory of this repository", name)
	}
	return os.WriteFile(p, []byte(name+"\n"), 0o600)
}

func persistedWorkspace(root string) string {
	b, err := os.ReadFile(filepath.Join(root, IndexDir, workspaceFile)) //nolint:gosec // G304: the index's own file
	if err != nil || len(b) > 256 {
		return ""
	}
	name := strings.TrimSpace(string(b))
	if !workspaceName.MatchString(name) || strings.Contains(name, "..") {
		return ""
	}
	return name
}
