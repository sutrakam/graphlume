package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/partition"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
)

// newPartitionCmd splits a set of symbols to change into groups that separate
// agents can work on apart.
func newPartitionCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "partition <symbol>...",
		Short: "Split the symbols a task changes into groups that can be worked on apart",
		Long: `Groups the symbols a task will change so that each group can go to its own
sub-agent or branch, and says how sure it is that the groups are apart.

  graphlume partition placeOrder cancelOrder renderCart sendEmail
  graphlume partition placeOrder refund --base origin/main --json

Two symbols share a group when they are in the same file, when one calls the
other through an exact or high edge, when both write the same table through
one, or when both call, through one, a symbol the change set touches. Reading a
table couples nothing, and neither does a medium or low edge. The change set is
the working tree against HEAD (--base measures from another revision; --changed
names the files instead).

A group is marked INDEPENDENCE UNPROVEN, with each reason, when one of its
symbols makes a call the index did not bind, sits in a language below the
coverage floor, is linked to another group by a medium or low edge, or when the
change set could not be read. An empty relationship is unresolved, not absent,
so "nothing found between them" is never reported as "independent".

Names must match one definition; for a name several share, pass the qualified
name the error lists. The output is the same for the same symbols in any order.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPartition(cmd, g, args)
		},
	}
	cmd.Flags().String("base", "", "revision the change set is measured from (default HEAD: the uncommitted working tree)")
	cmd.Flags().String("changed", "", "comma-separated changed file paths (default: read from git; an empty value is an empty change set)")
	return cmd
}

func runPartition(cmd *cobra.Command, g *Global, args []string) error {
	ctx := cmd.Context()
	base, _ := cmd.Flags().GetString("base")
	base = strings.TrimSpace(base)
	if strings.HasPrefix(base, "-") {
		return fmt.Errorf("--base %q is a revision, not an option", base)
	}

	s, err := openQuery(ctx, g)
	if err != nil {
		return err
	}
	defer s.close()
	deps := capability.NewDeps(s.reg, graph.NewForRun(s.db, s.runID))

	targets := make([]capability.Target, 0, len(args))
	for _, name := range args {
		tgt, err := capability.ResolveTarget(ctx, deps, s.runID, name)
		if err != nil {
			return partitionTargetError(ctx, s, name, err)
		}
		targets = append(targets, tgt)
	}

	opts := partition.Options{}
	if cmd.Flags().Changed("changed") {
		inline, _ := cmd.Flags().GetString("changed")
		opts.Changed, opts.ChangedRead = splitNonEmpty(inline, ","), true
	} else {
		entries, err := acquiregit.ChangedPaths(ctx, g.Config().RepoRoot, base)
		if err != nil {
			opts.ChangedUnreadReason = err.Error()
		} else {
			opts.ChangedRead = true
			for _, e := range entries {
				opts.Changed = append(opts.Changed, e.Path)
				if e.OrigPath != "" {
					opts.Changed = append(opts.Changed, e.OrigPath)
				}
			}
		}
	}

	rep, err := partition.Analyze(ctx, deps, s.runID, targets, opts)
	if err != nil {
		return err
	}
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), rep)
	}
	writePartitions(cmd.OutOrStdout(), rep)
	return nil
}

func partitionTargetError(ctx stdctx.Context, s *session, name string, err error) error {
	var amb *capability.AmbiguousTargetError
	switch {
	case errors.As(err, &amb):
		fqns := make([]string, len(amb.Candidates))
		for i, c := range amb.Candidates {
			fqns[i] = fmt.Sprintf("%s (%s:%d)", c.FQN, c.FilePath, c.Line)
		}
		return fmt.Errorf("%q names %d definitions; pass one of these qualified names instead:\n  %s",
			name, len(fqns), strings.Join(fqns, "\n  "))
	case errors.Is(err, capability.ErrTargetNotFound):
		return classed(errNotFound, fmt.Errorf("no symbol named %q in the index\n%s", name, absenceDiagnosis(ctx, s, name)))
	}
	return err
}

func writePartitions(out io.Writer, rep partition.Report) {
	targets, unproven := 0, 0
	for _, p := range rep.Partitions {
		targets += len(p.Members)
		if p.IndependenceUnproven {
			unproven++
		}
	}
	fmt.Fprintf(out, "%d partition(s) for %d target(s); %d marked independence unproven.\n",
		len(rep.Partitions), targets, unproven)
	for _, p := range rep.Partitions {
		names := make([]string, len(p.Members))
		for i, m := range p.Members {
			names[i] = m.Name
		}
		fmt.Fprintf(out, "\nPartition %d: %s\n", p.ID, strings.Join(names, ", "))
		fmt.Fprintf(out, "  files: %s\n", strings.Join(p.Files, ", "))
		for _, c := range p.Couplings {
			line := fmt.Sprintf("  coupled: %s %s and %s", c.Reason, c.A, c.B)
			if c.Via != "" {
				line += " via " + c.Via
			}
			if c.Confidence != "" {
				line += " (" + string(c.Confidence) + ")"
			}
			fmt.Fprintln(out, line)
		}
		if p.IndependenceUnproven {
			fmt.Fprintln(out, "  INDEPENDENCE UNPROVEN:")
			for _, r := range p.Reasons {
				fmt.Fprintf(out, "    - %s\n", r)
			}
		}
	}
	fmt.Fprintln(out)
	for _, c := range rep.Caveats {
		fmt.Fprintln(out, c)
	}
}
