package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/monorepo"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/spf13/cobra"
)

// addWorkspaceFlag gives a command that walks the repository --workspace.
func addWorkspaceFlag(cmd *cobra.Command, g *Global) {
	cmd.Flags().StringVar(&g.Workspace, "workspace", "",
		"index one workspace of a monorepo: a name from workspaces: in your config or .graphlume.yml, or a directory; "+
			"the members it depends on (go.work, pnpm-workspace.yaml, Maven modules, Bazel BUILD) are kept and sibling members excluded")
}

// applyWorkspace narrows cfg to the workspace --workspace names, by adding
// the out-of-scope members to its excludes. It only ever adds exclusions.
func applyWorkspace(cmd *cobra.Command, g *Global, cfg *config.Config) error {
	name := strings.TrimSpace(g.Workspace)
	roots, label := []string(nil), name
	if def, ok := cfg.Workspace(name); ok {
		roots = def.Roots
	} else {
		if msg := config.WorkspaceRootProblem(name); msg != "" {
			return fmt.Errorf("%w: --workspace %q: no workspace has that name%s, and as a directory it %s",
				errInvalidArgument, name, definedWorkspaces(*cfg), msg)
		}
		roots = []string{name}
	}
	for _, r := range roots {
		st, err := os.Stat(filepath.Join(cfg.RepoRoot, filepath.FromSlash(r)))
		if err != nil || !st.IsDir() {
			return fmt.Errorf("%w: --workspace %q: %q is not a directory of this repository%s",
				errInvalidArgument, name, r, definedWorkspaces(*cfg))
		}
	}
	sc, err := monorepo.Resolve(cmd.Context(), cfg.RepoRoot, roots)
	if err != nil {
		return fmt.Errorf("--workspace %q: %w", name, err)
	}
	if len(sc.Members) == 0 {
		return fmt.Errorf("--workspace %q: this repository has no go.work, pnpm-workspace.yaml, Maven modules "+
			"or Bazel packages, so there are no sibling members to leave out; use index.exclude instead", name)
	}
	cfg.Exclude = append(cfg.Exclude, sc.Exclude...)
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("--workspace %q: %w", name, err)
	}
	// Said even under --quiet, like the config's own warnings: a manifest
	// that did not parse narrowed nothing, and the user should know why.
	for _, p := range sc.Problems {
		warnLine(cmd.ErrOrStderr(), "graphlume: warning: ", "workspace: "+p)
	}
	if !g.Quiet {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(),
			"graphlume: workspace %s: %d of %d members in scope from %s; %d sibling member(s) excluded\n",
			label, len(sc.InScope), len(sc.Members), strings.Join(sc.Roots, ", "), len(sc.Exclude))
	}
	return nil
}

// definedWorkspaces names the workspaces the configuration defines, for an
// error that says what could have been meant.
func definedWorkspaces(cfg config.Config) string {
	if len(cfg.Workspaces) == 0 {
		return ""
	}
	names := make([]string, len(cfg.Workspaces))
	for i, w := range cfg.Workspaces {
		names[i] = w.Name
	}
	return " (defined: " + strings.Join(names, ", ") + ")"
}
