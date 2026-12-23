package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/acquire/workspace"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/janitor"
	"github.com/sutrakam/graphlume/internal/multirepo"
)

// newWorkspaceCmd creates the `graphlume workspace` parent command.
func newWorkspaceCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workspace",
		Short: "Inspect multi-project workspaces and global registry",
		Long: `Inspects monorepo and polyrepo workspaces, detects service partitions,
lists projects registered across the local machine, and records and queries the
contracts that link services to each other ('sync' and 'links').`,
	}

	cmd.AddCommand(newWorkspaceDetectCmd(g))
	cmd.AddCommand(newWorkspaceListCmd(g))
	cmd.AddCommand(newWorkspacePruneCmd(g))
	cmd.AddCommand(newWorkspaceSyncCmd(g))
	cmd.AddCommand(newWorkspaceLinksCmd(g))
	// Persistent so `sync` and `links` cannot disagree about which database a
	// workspace lives in.
	cmd.PersistentFlags().String("workspace-db", "",
		"the workspace database (default <workspace root>/.graphlume/workspace.db)")
	return cmd
}

func newWorkspaceDetectCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "detect",
		Short: "Detect whether the current repository root is a partitioned multi-service workspace",
		Long: `Scans the current project root to classify topology:
  - single_repo: one codebase with standard layout
  - explicit_manifest: defined via .graphlume/workspace.yaml
  - polyrepo: multiple child directories containing independent .git repositories
  - monorepo: multiple services detected via go.work, package.json, or service folders`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := g.Config().RepoRoot
			topo, err := workspace.DetectWorkspace(root)
			if err != nil {
				return fmt.Errorf("detect workspace %s: %w", root, err)
			}

			out := cmd.OutOrStdout()
			if g.JSON {
				return emitJSON(out, topo)
			}

			if !topo.IsWorkspace {
				_, _ = fmt.Fprintf(out, "Topology: Single repository\nRoot: %s\n", topo.Root)
				return nil
			}

			_, _ = fmt.Fprintf(out, "Topology: Partitioned Workspace (%s)\n", topo.Type)
			_, _ = fmt.Fprintf(out, "Root:     %s\n\n", topo.Root)
			_, _ = fmt.Fprintf(out, "Detected %d service partition(s):\n", len(topo.Services))

			w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "  SERVICE\tROLE\tPATH\tMANIFEST")
			for _, s := range topo.Services {
				manifest := s.Manifest
				if manifest == "" {
					manifest = "—"
				}
				_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", s.ID, s.Role, s.RelPath, manifest)
			}
			return w.Flush()
		},
	}
}

func newWorkspaceListCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all repositories registered in ~/.graphlume/registry.json",
		Long:  `Displays all projects currently tracked in the global control plane.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("resolve user home: %w", err)
			}

			reg, err := multirepo.LoadGlobalRegistry(home)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			if g.JSON {
				// The registry carries its own file-format version under
				// schema_version, the key emitJSON stamps with the output's:
				// passed as it is, the document held the key twice.
				return emitJSON(out, workspaceListJSON{
					RegistrySchemaVersion: reg.SchemaVersion, UpdatedAt: reg.UpdatedAt, Projects: reg.Projects,
				})
			}

			if len(reg.Projects) == 0 {
				_, _ = fmt.Fprintln(out, "No projects registered in global registry (~/.graphlume/registry.json).")
				_, _ = fmt.Fprintln(out, "Run 'graphlume init' or 'graphlume setup' in a project to register it.")
				return nil
			}

			_, _ = fmt.Fprintf(out, "Registered Projects (%d):\n\n", len(reg.Projects))
			running := runningCommandsByRoot()
			w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "  ID\tMODE\tSTATUS\tSIZE\tLAST INDEXED\tRUNNING\tROOT PATH")
			for _, p := range reg.Projects {
				status, size := "indexed", "-"
				if p.LastIndexedAt == "" {
					status = "not indexed"
				}
				if _, err := os.Stat(p.RootPath); err != nil && errors.Is(err, fs.ErrNotExist) {
					status = "missing"
				} else {
					size = humanBytes(dirSize(filepath.Join(p.RootPath, IndexDir)))
				}
				last := "-"
				if len(p.LastIndexedAt) >= 10 {
					last = p.LastIndexedAt[:10]
				}
				active := "-"
				if cmds := running[multirepo.CanonicalPath(p.RootPath)]; len(cmds) > 0 {
					for i, c := range cmds {
						switch c {
						case "serve", "ui":
							cmds[i] = "serving"
						case "watch":
							cmds[i] = "watched"
						}
					}
					active = strings.Join(cmds, ",")
				}
				cleanPath := p.RootPath
				if rel, err := filepath.Rel(home, p.RootPath); err == nil && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, "..") {
					cleanPath = "~/" + rel
				}
				_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\t%s\t%s\n", p.ID, p.Mode, status, size, last, active, cleanPath)
			}
			return w.Flush()
		},
	}
}

func newWorkspacePruneCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Drop registry entries whose project folder no longer exists",
		Long: `Removes every project from ~/.graphlume/registry.json whose folder is gone
(the ones 'workspace list' shows as missing). A folder that cannot be read for
another reason, such as a permission error, is kept. Nothing in a project folder
is deleted. It also removes the temporary directories that a killed GraphLume
run left behind (their owner is gone and they are over an hour old), and
bounds the containerised Java build caches (Maven, Gradle, coursier): an
artifact unused for 60 days goes, then the least recently used until they fit
accuracy.indexers.jvm_cache_max (default 5g).

A folder that is missing is not always gone: one on a drive or network share
that is not mounted looks the same. So, like clean, prune lists what it would
drop and asks first; without a terminal to ask on it needs --yes. An entry
whose parent folder is missing too is marked, since that is how an unmounted
drive looks. With --dry-run it only lists what would be dropped.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("resolve user home: %w", err)
			}
			dry, _ := cmd.Flags().GetBool("dry-run")
			yes, _ := cmd.Flags().GetBool("yes")
			out := cmd.OutOrStdout()

			reg, err := multirepo.LoadGlobalRegistry(home)
			if err != nil {
				return err
			}
			var candidates []multirepo.ProjectEntry
			for _, p := range reg.Projects {
				if folderGone(p.RootPath) {
					candidates = append(candidates, p)
				}
			}

			if !dry && len(candidates) > 0 && !yes {
				ok, err := confirmPrune(out, cmd, candidates)
				if err != nil || !ok {
					return err
				}
			}

			dropped := candidates
			if !dry && len(candidates) > 0 {
				confirmed := make(map[string]bool, len(candidates))
				for _, p := range candidates {
					confirmed[p.ID] = true
				}
				dropped = nil
				err := multirepo.MutateGlobalRegistry(cmd.Context(), home, func(reg *multirepo.GlobalRegistry) error {
					kept := make([]multirepo.ProjectEntry, 0, len(reg.Projects))
					for _, p := range reg.Projects {
						// Only what was listed, and only if it is still gone.
						if confirmed[p.ID] && folderGone(p.RootPath) {
							dropped = append(dropped, p)
						} else {
							kept = append(kept, p)
						}
					}
					reg.Projects = kept
					return nil
				})
				if err != nil {
					return err
				}
			}

			var swept []string
			jvmRemoved := 0
			if !dry {
				swept = sweepAbandonedTemp()
				jvmRemoved, err = pruneJVMCache(g.Config())
				if err != nil {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: JVM cache prune: %v\n", err)
				}
			}
			if g.JSON {
				if dropped == nil {
					dropped = []multirepo.ProjectEntry{}
				}
				if swept == nil {
					swept = []string{}
				}
				return emitJSON(out, map[string]any{"dry_run": dry, "pruned": dropped, "temp_removed": swept, "jvm_cache_removed": jvmRemoved})
			}
			if len(swept) > 0 {
				_, _ = fmt.Fprintf(out, "Removed %d abandoned temporary director(ies).\n", len(swept))
			}
			if jvmRemoved > 0 {
				_, _ = fmt.Fprintf(out, "Removed %d cached JVM artifact(s) to keep the JVM home within its limits.\n", jvmRemoved)
			}
			if len(dropped) == 0 {
				_, _ = fmt.Fprintln(out, "Nothing to prune: every registered project folder exists.")
				return nil
			}
			verb := "Pruned"
			if dry {
				verb = "Would prune"
			}
			_, _ = fmt.Fprintf(out, "%s %d project(s) whose folder is gone:\n", verb, len(dropped))
			printPruneList(out, dropped)
			return nil
		},
	}
	cmd.Flags().Bool("dry-run", false, "list the entries that would be dropped without changing the registry")
	cmd.Flags().BoolP("yes", "y", false, "do not ask for confirmation (required without a terminal)")
	return cmd
}

// sweepAbandonedTemp removes the temporary directories that GraphLume runs
// killed before their cleanup left in the system temporary directory. init,
// index and watch call it as they start, and workspace prune calls it too.
func sweepAbandonedTemp() []string {
	return janitor.Sweep(janitor.Prefixes)
}

// pruneJVMCache bounds the containerised Java build caches by age and by
// accuracy.indexers.jvm_cache_max, and returns how many artifacts went.
func pruneJVMCache(cfg config.Config) (int, error) {
	limit := cfg.IndexerJVMCacheMax
	if limit == "" {
		limit = indexer.DefaultJVMCacheMax
	}
	maxBytes, err := indexer.ParseCacheSize(limit)
	if err != nil {
		return 0, fmt.Errorf("accuracy.indexers.jvm_cache_max: %w", err)
	}
	return indexer.PruneJVMCache(indexer.JVMHomeDir(), maxBytes, time.Now())
}

// folderGone reports that a project folder does not exist. A folder that
// cannot be read for another reason is not gone.
func folderGone(root string) bool {
	_, err := os.Stat(root) //nolint:gosec // G703: a registered project folder; only stat'ed to see whether it exists
	return err != nil && errors.Is(err, fs.ErrNotExist)
}

// printPruneList lists registry entries, marking the ones whose parent folder
// is missing too: that is how a project on an unmounted drive looks.
func printPruneList(w io.Writer, entries []multirepo.ProjectEntry) {
	for _, p := range entries {
		note := ""
		if folderGone(filepath.Dir(p.RootPath)) {
			note = "\t(its parent folder is missing too: a drive that is not mounted?)"
		}
		_, _ = fmt.Fprintf(w, "  %s\t%s%s\n", p.ID, p.RootPath, note)
	}
}

// confirmPrune asks before dropping registry entries, as clean asks before a
// broad cleanup: on a terminal it asks, without one it refuses unless --yes.
func confirmPrune(out io.Writer, cmd *cobra.Command, candidates []multirepo.ProjectEntry) (bool, error) {
	if !isInteractiveTerminal() {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Would prune %d project(s) whose folder is missing:\n", len(candidates))
		printPruneList(cmd.ErrOrStderr(), candidates)
		return false, exitUsage(fmt.Errorf("%w: refusing to drop %d registry entr(ies) without confirmation: no terminal to ask on. "+
			"Run it again with --yes, or preview it with --dry-run", errInvalidArgument, len(candidates)))
	}
	u := NewUI(out)
	u.Warn("You are about to drop %d project(s) from the registry. Nothing on disk is deleted.", len(candidates))
	printPruneList(out, candidates)
	u.Prompt("Are you sure you want to proceed?", false)
	scanner := bufio.NewScanner(cmd.InOrStdin())
	if scanner.Scan() {
		if ans := strings.ToLower(strings.TrimSpace(scanner.Text())); ans == "y" || ans == "yes" {
			return true, nil
		}
	} else {
		_, _ = fmt.Fprintln(out)
	}
	_, _ = fmt.Fprintln(out, "Prune aborted.")
	return false, nil
}

// runningCommandsByRoot maps each canonical project root to the GraphLume
// commands (serve, watch, ui, enrich) running in it.
func runningCommandsByRoot() map[string][]string {
	out := map[string][]string{}
	entries, err := projectProcesses()
	if err != nil {
		return out
	}
	self := os.Getpid()
	for _, e := range entries {
		if e.Project == "" || e.PID <= 0 || e.PID == self {
			continue
		}
		root := multirepo.CanonicalPath(e.Project)
		out[root] = append(out[root], e.Command)
	}
	return out
}

// workspaceListJSON is `workspace list --json`: the global registry, with its
// file-format version under its own name.
type workspaceListJSON struct {
	RegistrySchemaVersion int                      `json:"registry_schema_version"`
	UpdatedAt             string                   `json:"updated_at"`
	Projects              []multirepo.ProjectEntry `json:"projects"`
}
