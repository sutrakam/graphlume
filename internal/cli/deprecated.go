package cli

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/deprecated"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// newDeprecatedCmd is the terminal form of the deprecated tool: the
// definitions their authors marked deprecated, with the callers that remain.
func newDeprecatedCmd(g *Global) *cobra.Command {
	var (
		pathPrefix string
		limit      int
		floor      string
	)
	cmd := &cobra.Command{
		Use:   "deprecated",
		Short: "List deprecated definitions and the callers that still use them",
		Long: `Lists the definitions their authors marked deprecated, most-used first, with
the callers the index still holds for each, counted by confidence tier.

  graphlume deprecated
  graphlume deprecated --path internal/billing/
  graphlume deprecated --min-confidence high --json

The marker is the language's own: a Go "Deprecated:" paragraph in the doc
comment, @Deprecated, JSDoc or TSDoc @deprecated, C# [Obsolete], Rust
#[deprecated] and Python warnings.deprecated.

A caller's tier is the confidence of the edge: exact, high, medium or low. A use
the index cannot bind (reflection, a name looked up at run time, another
repository) is not counted, so no caller listed does not mean none exists. A
caller that is itself deprecated is left out.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c := model.Confidence(floor)
			if floor != "" && !c.Valid() {
				return fmt.Errorf("--min-confidence %q: want exact, high, medium or low", floor)
			}
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()
			rep, err := deprecated.Find(ctx, s.reg, s.runID, deprecated.Options{Path: pathPrefix, Limit: limit, MinConfidence: c})
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			renderDeprecated(cmd.OutOrStdout(), rep)
			return nil
		},
	}
	cmd.Flags().StringVar(&pathPrefix, "path", "", "only report definitions in files under this path prefix")
	cmd.Flags().IntVarP(&limit, "limit", "n", deprecated.DefaultLimit, "maximum deprecated definitions to list")
	cmd.Flags().StringVar(&floor, "min-confidence", "", "weakest caller to count: exact, high, medium or low (default: all)")
	return cmd
}

func renderDeprecated(out io.Writer, rep deprecated.Report) {
	if rep.Deprecated == 0 {
		fmt.Fprintln(out, "No deprecated definitions found.")
		fmt.Fprintf(out, "\n%s\n", wrapText(rep.Limits, 100))
		return
	}
	fmt.Fprintf(out, "%d deprecated definition(s); %d remaining caller(s)%s.\n\n",
		rep.Deprecated, rep.Callers, tierSummary(rep.ByTier))
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	fmt.Fprintln(tw, "SYMBOL\tLOCATION\tCALLERS\tCALLER LOCATIONS")
	for _, e := range rep.Entries {
		where := "-"
		for i, c := range e.Callers {
			if i == 0 {
				where = ""
			} else {
				where += ", "
			}
			if i == 3 {
				where += fmt.Sprintf("+%d more", len(e.Callers)-3)
				break
			}
			where += fmt.Sprintf("%s:%d (%s)", c.Path, c.Line, c.Confidence)
		}
		fmt.Fprintf(tw, "%s\t%s:%d\t%d\t%s\n", e.Name, e.Path, e.Line, len(e.Callers), where)
	}
	_ = tw.Flush()
	if rep.Truncated {
		fmt.Fprintf(out, "\nShowing %d of %d; raise --limit for more.\n", len(rep.Entries), rep.Deprecated)
	}
	fmt.Fprintf(out, "\n%s\n", wrapText(rep.Limits, 100))
}

// tierSummary renders " (2 high, 1 low)" for the tiers that have callers.
func tierSummary(by map[string]int) string {
	s := ""
	for _, t := range []string{"exact", "high", "medium", "low"} {
		if by[t] == 0 {
			continue
		}
		if s != "" {
			s += ", "
		}
		s += fmt.Sprintf("%d %s", by[t], t)
	}
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}
