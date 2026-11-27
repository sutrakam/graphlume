package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/prune"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// resolveUserPath reads a relative path the way every other command does: from
// the project root that --project names, falling back to the current directory
// when the file is not there (a path typed relative to the shell).
func resolveUserPath(root, p string) string {
	if p == "" || filepath.IsAbs(p) || root == "" {
		return p
	}
	if inRoot := filepath.Join(root, filepath.FromSlash(p)); fileExists(inRoot) {
		return inRoot
	}
	return p
}

func fileExists(p string) bool {
	info, err := os.Stat(p) //nolint:gosec // G703: a path the local user typed, joined to their own project root
	return err == nil && !info.IsDir()
}

// readRegularFile reads p only when it is a regular file (following a
// symlink). A FIFO would block os.ReadFile in open(2) until a writer appears,
// and a device can be endless, so anything else is refused before it is
// opened.
func readRegularFile(p string) ([]byte, error) {
	info, err := os.Stat(p) //nolint:gosec // G703: a path the local user typed
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	return os.ReadFile(p) //nolint:gosec // the file argument is typed by the local user running the CLI
}

func newPruneCmd(g *Global) *cobra.Command {
	var (
		noDocstrings bool
		placeholder  string
	)

	cmd := &cobra.Command{
		Use:   "outline <file>",
		Short: "Strip implementation bodies from a source file, keeping signatures and docstrings",
		Long: `AST Pruning removes method and function bodies from source files while preserving
type declarations, interfaces, function signatures, return types, and docstrings.

What it saves depends on how much of the file is bodies: measured on this
project, about 58% of internal/config/config.go, and nothing for formats it
cannot prune (Markdown, YAML), which come back unchanged.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			filePath := args[0]
			src, err := readRegularFile(resolveUserPath(g.Config().RepoRoot, filePath))
			if err != nil {
				return fmt.Errorf("read file: %w", err)
			}

			opts := prune.DefaultOptions()
			opts.KeepDocstrings = !noDocstrings
			if placeholder != "" {
				opts.Placeholder = placeholder
			}

			pruned, err := prune.PruneFileWithOptions(filePath, src, opts)
			if err != nil {
				return fmt.Errorf("prune file: %w", err)
			}

			// Values are masked the way the index masks them: a pruned .tf
			// keeps its blocks and keys, and loses what they are set to.
			served, _ := security.MaskValues(filePath, string(pruned))
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"path":             filePath,
					"original_bytes":   len(src),
					"pruned_bytes":     len(pruned),
					"saved_tokens_pct": fmt.Sprintf("%.1f%%", float64(len(src)-len(pruned))/float64(len(src))*100),
					"content":          served,
				})
			}

			_, err = fmt.Fprint(cmd.OutOrStdout(), served)
			return err
		},
	}

	cmd.Flags().BoolVar(&noDocstrings, "no-docstrings", false, "strip docstrings as well as bodies")
	cmd.Flags().StringVar(&placeholder, "placeholder", "/* ... */", "placeholder text to place in stripped bodies")
	return cmd
}
