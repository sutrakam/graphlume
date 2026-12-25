package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/prune"
	"github.com/sutrakam/graphlume/internal/security"
)

func fileExists(p string) bool {
	info, err := os.Stat(p) //nolint:gosec // G703: a path the local user typed, joined to their own project root
	return err == nil && !info.IsDir()
}

// outlineRelPath turns the file argument of `outline` into a path relative to
// the project root that --project names. A relative path is read from that
// root, falling back to the current directory when the file is not there (a
// path typed relative to the shell); an absolute path is accepted when it
// lies inside the root. A path that is outside it is refused here, and
// whatever reaches the read is contained again by security.ReadFileContained,
// so ".." and a symlink that leads out are refused there.
func outlineRelPath(root, arg string) (string, error) {
	p := arg
	if !filepath.IsAbs(p) {
		if pathPresent(filepath.Join(root, filepath.FromSlash(p))) {
			return p, nil
		}
		abs, err := filepath.Abs(p)
		if err != nil || !pathPresent(abs) {
			// Not here either: the contained read reports the path.
			return p, nil //nolint:nilerr // the error is the read's to report
		}
		p = abs
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	candidates := []string{p, filepath.Join(resolvedOr(filepath.Dir(p)), filepath.Base(p))}
	for _, r := range []string{absRoot, resolvedOr(absRoot)} {
		for _, c := range candidates {
			if rel, err := filepath.Rel(r, c); err == nil && rel != ".." &&
				!strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.ToSlash(rel), nil
			}
		}
	}
	return "", outsideRepositoryError(arg, absRoot)
}

// pathPresent reports whether p names anything, a dangling link included. It
// only steers which path is read; the read itself is contained.
func pathPresent(p string) bool {
	_, err := os.Lstat(p) //nolint:gosec // G703: only probed; the read is contained
	return err == nil
}

func outsideRepositoryError(arg, root string) error {
	return fmt.Errorf("%s is outside the repository %s: outline reads only files inside the project, "+
		"as the MCP outline tool does — pass a path inside it, or run with --project <the repository that holds the file>", arg, root)
}

// outlineReadError restates a refused contained read in terms of the fix.
func outlineReadError(arg, root string, err error) error {
	switch {
	case errors.Is(err, security.ErrAbsolutePath), errors.Is(err, security.ErrOutsideRoot):
		return outsideRepositoryError(arg, root)
	case errors.Is(err, security.ErrNotRegular):
		return fmt.Errorf("%s is not a regular file: %w", arg, err)
	}
	return fmt.Errorf("read file: %w", err)
}

// toolStateDirs hold tool state, not repository files (the index and audit
// log, git's config). The MCP tools never serve a file under them, and
// neither does outline.
var toolStateDirs = []string{".graphlume", ".git"}

func inToolStateDir(rel string) bool {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.ReplaceAll(rel, `\`, "/"))))
	for _, part := range strings.Split(clean, "/") {
		for _, d := range toolStateDirs {
			if strings.EqualFold(part, d) {
				return true
			}
		}
	}
	return false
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
			root := g.Config().RepoRoot
			if root == "" {
				root = "."
			}
			if abs, err := filepath.Abs(root); err == nil {
				root = abs
			}
			rel, err := outlineRelPath(root, filePath)
			if err != nil {
				return err
			}
			errStateDir := fmt.Errorf("%s: files under .graphlume/ and .git/ hold tool state, not repository files, and are never outlined", filePath)
			if inToolStateDir(rel) {
				return errStateDir
			}
			// Contained, regular files only, never blocking on a FIFO:
			// ".." and a symlink that leads out of the root are refused.
			src, resolved, err := security.ReadFileContained(root, rel)
			if err != nil {
				return outlineReadError(filePath, root, err)
			}
			if r, err := filepath.Rel(resolvedOr(root), resolved); err == nil && inToolStateDir(r) {
				return errStateDir
			}
			full := filepath.Join(root, filepath.FromSlash(rel))
			if secretBearingFile(root, full) {
				notice := security.SuppressedNotice(filePath, string(src))
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), map[string]any{"path": filePath, "suppressed": true, "content": notice})
				}
				_, err := fmt.Fprintln(cmd.OutOrStdout(), notice)
				return err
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

			// Redacted the way the index redacts file text: values masked (a
			// pruned .tf keeps its blocks and keys, and loses what they are
			// set to), then credentials replaced by their placeholders. The
			// Claude Code hook serves outline in place of a file read, and it
			// printed every token the index had redacted.
			// A link is redacted by the format of the file it leads to as well.
			served, _ := security.RedactFile(filePath, string(pruned))
			if r := repoRelative(resolvedOr(root), resolved); r != rel {
				served, _ = security.RedactFile(r, served)
			}
			if g.JSON {
				// An empty file saves nothing; dividing by its length would
				// print NaN%.
				saved := 0.0
				if len(src) > 0 {
					saved = float64(len(src)-len(pruned)) / float64(len(src)) * 100
				}
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"path":             filePath,
					"original_bytes":   len(src),
					"pruned_bytes":     len(pruned),
					"saved_tokens_pct": fmt.Sprintf("%.1f%%", saved),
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

// secretBearingFile judges a file by its path inside the repository and by
// where it resolves to, so a link named notes.py that points at .env is
// caught, and a checkout that happens to live under a directory called
// secrets is not.
func secretBearingFile(root, full string) bool {
	base := resolvedOr(root)
	for _, p := range []string{full, resolvedOr(full)} {
		if security.IsSecretBearingPath(repoRelative(base, p)) {
			return true
		}
	}
	return false
}

func repoRelative(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.Base(p)
	}
	return filepath.ToSlash(rel)
}

func resolvedOr(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
