package cli

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/packaging"
)

const (
	subagentSource  = "claude-plugin/agents/graphlume-explorer.md"
	subagentInstall = ".claude/agents/graphlume-explorer.md"
)

// installSubagent writes the graphlume-explorer subagent into the project's
// .claude/agents. A file already there is left alone, edited or not, so setup
// never clobbers a subagent the user tuned. It returns the project-relative
// path and whether it was (or with dryRun would be) written.
func installSubagent(root string, dryRun bool) (string, bool, error) {
	data, err := fs.ReadFile(packaging.Skills, subagentSource)
	if err != nil {
		return subagentInstall, false, err
	}
	// .claude/ is often committed: never write through a link out of the project.
	if _, err := security.ValidatePath(root, subagentInstall); err != nil {
		return subagentInstall, false, fmt.Errorf("refusing to install the subagent at %s: %w", subagentInstall, err)
	}
	dst := filepath.Join(root, filepath.FromSlash(subagentInstall))
	if _, err := os.Lstat(dst); err == nil {
		return subagentInstall, false, nil
	}
	if dryRun {
		return subagentInstall, true, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return subagentInstall, false, err
	}
	return subagentInstall, true, writeFileAtomicMode(dst, data, 0o644)
}

func printSubagentInstall(out io.Writer, path string, wrote, dryRun bool) {
	switch {
	case !wrote:
		_, _ = fmt.Fprintf(out, "GraphLume subagent already present at %s.\n", path)
	case dryRun:
		_, _ = fmt.Fprintf(out, "Would install the graphlume-explorer subagent at %s.\n", path)
	default:
		_, _ = fmt.Fprintf(out, "Installed the graphlume-explorer subagent at %s.\n", path)
	}
}
