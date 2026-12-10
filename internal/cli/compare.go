package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/diffgraph"
	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
	"github.com/satyendrakumarsingh/graphlume/internal/snapcompare"
)

// newCompareCmd compares the shared-store indexes of two commits.
func newCompareCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "compare <base> <head>",
		Short: "Show which symbols and relationships were added, removed or changed between two indexed commits",
		Long: `Compares the committed indexes of two commits from this repository's shared
index store and reports what changed about the code's facts: symbols and
relationships added, removed or changed, matched on stable keys (path, name and
kind for a symbol; both ends and the kind for an edge), never on line numbers.

Each side is a commit id (or a unique prefix of at least 7 hex digits) whose
index the shared store already holds; 'graphlume index' at that commit commits
it there. Nothing here runs git or builds an index: a commit the store has not
seen fails and says so.

  graphlume compare 8f3c1ab a19d7e0
  graphlume compare 8f3c1ab a19d7e0 --json

Use 'graphlume diff' to compare runs inside one index or two index files.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := g.Config().RepoRoot
			if root == "" {
				return errors.New("compare: this is not a git repository, so it has no shared index store")
			}
			var opts []diffgraph.Option
			if n, _ := cmd.Flags().GetInt("max-per-section"); n > 0 {
				opts = append(opts, diffgraph.WithMaxPerSection(n))
			}
			rep, err := snapcompare.Commits(cmd.Context(), snapcompare.StoreFinder(root), args[0], args[1], opts...)
			if err != nil {
				if errors.Is(err, sharedstore.ErrNoStore) {
					return fmt.Errorf("compare: %w", err)
				}
				return err
			}
			if jsonOut, _ := cmd.Flags().GetBool("json"); jsonOut {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			if err := diffgraph.Render(cmd.OutOrStdout(), rep); err != nil {
				return fmt.Errorf("compare: render report: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().Int("max-per-section", 0, "cap the changes reported per section (0 = default)")
	return cmd
}
