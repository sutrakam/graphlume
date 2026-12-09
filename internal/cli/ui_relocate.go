package cli

import (
	"bufio"
	stdctx "context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// repoIdentity is what names a repository across a move: its origin remote
// URL and its first commit. Either is empty when git cannot say.
func repoIdentity(ctx stdctx.Context, root string) (origin, rootCommit string) {
	if out, err := gitexec.Command(ctx, root, "config", "--get", "remote.origin.url").Output(); err == nil {
		origin = strings.TrimSpace(string(out))
	}
	if out, err := gitexec.Command(ctx, root, "rev-list", "--max-parents=0", "HEAD").Output(); err == nil {
		roots := strings.Fields(string(out))
		slices.Sort(roots)
		if len(roots) > 0 {
			rootCommit = roots[0]
		}
	}
	return origin, rootCommit
}

// rebindCandidate is a registered project whose directory is gone and whose
// recorded origin and root commit are those of the repository at root: the
// same repository, moved. nil when there is none, or root has no identity.
func rebindCandidate(ctx stdctx.Context, home, root string) *multirepo.ProjectEntry {
	origin, rc := repoIdentity(ctx, root)
	if origin == "" || rc == "" {
		return nil
	}
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil {
		return nil
	}
	for i := range reg.Projects {
		p := reg.Projects[i]
		if p.Origin != origin || p.RootCommit != rc || isDir(p.RootPath) {
			continue
		}
		return &p
	}
	return nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// offerRebind asks whether root is the project c, moved, and relocates c to
// root on a yes. It reports whether it did.
func offerRebind(ctx stdctx.Context, home, root string, c *multirepo.ProjectEntry, in io.Reader, out io.Writer) bool {
	_, _ = fmt.Fprintf(out, "%s has the origin and first commit of project %s, whose directory %s is gone.\nRebind %s to this directory (keeps its attachment)? [y/N] ",
		root, c.ID, c.RootPath, c.ID)
	line, _ := bufio.NewReader(in).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		return false
	}
	if err := multirepo.RelocateProject(ctx, home, c.ID, root); err != nil {
		_, _ = fmt.Fprintf(out, "could not rebind: %v\n", err)
		return false
	}
	_, _ = fmt.Fprintf(out, "Rebound %s to %s.\n", c.ID, root)
	return true
}

func newUIRelocateCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "relocate <id> <newpath>",
		Short: "Point a registered project at its new directory after a move",
		Long: `Updates the registry when a repository's directory moved. The project keeps its
ID, so its hub attachment survives. The new path must be an existing directory
that no other project uses. Run 'graphlume index' there afterwards if the index
did not move with it.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := hubHome()
			if err != nil {
				return err
			}
			if !isDir(args[1]) {
				return fmt.Errorf("%s is not a directory", args[1])
			}
			if err := multirepo.RelocateProject(cmd.Context(), home, args[0], args[1]); err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"project": args[0], "path": multirepo.CanonicalPath(args[1])})
			}
			NewUI(cmd.OutOrStdout()).Success("Relocated %s to %s.", args[0], multirepo.CanonicalPath(args[1]))
			return nil
		},
	}
}
