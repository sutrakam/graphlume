package cli

import (
	stdctx "context"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/satyendrakumarsingh/graphlume/internal/observed"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"

	"github.com/spf13/cobra"
)

// maxProfileFile bounds the profile read from disk; a pprof file is gzip, so
// the decoder bounds what it expands to separately.
const maxProfileFile = 128 << 20

func newTracesCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "traces",
		Short: "Calls seen running, from a profile of the program",
		Long: `Profiles of the running program, as evidence the source alone cannot give.

An observed call is a tier of its own: it was seen on the stack at run time, which
covers dynamic dispatch and reflection, and it covers only the paths that one run
took. It is labelled "observed" wherever it is shown and is never mixed into the
exact, high, medium and low tiers, which describe what the source proves.`,
	}
	cmd.AddCommand(newTracesImportCmd(g))
	return cmd
}

func newTracesImportCmd(g *Global) *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "import <profile>",
		Short: "Import a Go pprof, Python cProfile or JavaScript --cpu-prof profile",
		Long: `Reads a profile and records the calls in it as observed calls, in
.graphlume/observed.db beside the index. Calls whose two ends are each one indexed
function or method become observed edges; the rest are counted and left out
rather than guessed.

  Go          go test -cpuprofile cpu.pprof, or net/http/pprof        (pprof)
  Python      python -m cProfile -o run.prof app.py                    (cprofile)
  JavaScript  node --cpu-prof app.js, which writes a .cpuprofile file  (cpuprofile)

The format is detected from the file; --format overrides it. Importing again
replaces the earlier profile of the same format. The 'context' command ranks
code the profile saw hot ahead of code it did not.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			f, err := security.OpenRegular(args[0])
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			raw, err := io.ReadAll(io.LimitReader(f, maxProfileFile+1))
			if err != nil {
				return err
			}
			if len(raw) > maxProfileFile {
				return fmt.Errorf("%s is larger than %d MiB", args[0], maxProfileFile>>20)
			}
			src := observed.Detect(raw)
			if format != "" {
				src = observed.Source(format)
			}
			calls, err := observed.Parse(src, raw)
			if err != nil {
				return fmt.Errorf("read %s as %s: %w", args[0], src, err)
			}
			if len(calls) == 0 {
				return fmt.Errorf("%s (%s) holds no calls between named functions", args[0], src)
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()
			files, err := s.reg.Files(ctx, s.runID)
			if err != nil {
				return err
			}
			syms, err := s.reg.Symbols(ctx, s.runID)
			if err != nil {
				return err
			}
			paths := make(map[int64]string, len(files))
			for _, fl := range files {
				paths[fl.ID] = fl.Path
			}
			res := observed.Resolve(syms, paths, calls)

			if err := observed.Save(ctx, observed.DBPath(g.DBPath()), src, calls); err != nil {
				return err
			}

			names := make(map[int64]string, len(syms))
			for _, sy := range syms {
				names[sy.ID] = sy.Name
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"format": src, "tier": observed.Tier, "calls": len(calls),
					"edges": res.Edges, "unresolved": res.Unresolved,
				})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s: %d call(s) recorded, %d matched to indexed code, %d left out (an end the index lacks or holds more than once).\n\n",
				src, len(calls), len(res.Edges), res.Unresolved)
			if len(res.Edges) > 0 {
				tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
				fmt.Fprintln(tw, "  CALLER\tCALLEE\tCALLS\tTIER")
				for i, e := range res.Edges {
					if i == 20 {
						fmt.Fprintf(tw, "  ... %d more\t\t\t\n", len(res.Edges)-i)
						break
					}
					fmt.Fprintf(tw, "  %s\t%s\t%d\t%s\n", names[e.CallerID], names[e.CalleeID], e.Call.Calls, e.Tier)
				}
				_ = tw.Flush()
				fmt.Fprintln(out)
			}
			fmt.Fprintln(out, "Observed calls were seen running in this profile; the source does not prove them, and a path the run did not take is absent, not dead.")
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "", "profile format: pprof, cprofile or cpuprofile (default: detected)")
	return cmd
}

// observedHotness is how hot each indexed symbol ran in the imported profiles,
// for the context ranking. No imported profile is nil, not an error: the
// ranking then is exactly what it was.
func observedHotness(ctx stdctx.Context, g *Global, s *session) map[int64]float64 {
	return observedHotnessFor(ctx, g, s.reg, s.runID)
}

// observedHotnessFor is observedHotness over a registry and run, the form the
// MCP server's context packs read it in.
func observedHotnessFor(ctx stdctx.Context, g *Global, reg *registry.Registry, runID int64) map[int64]float64 {
	calls, err := observed.Load(ctx, observed.DBPath(g.DBPath()))
	if err != nil {
		g.Log().Warn("observed profile not used for ranking", "error", err)
		return nil
	}
	if len(calls) == 0 {
		return nil
	}
	files, err := reg.Files(ctx, runID)
	if err != nil {
		return nil
	}
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		return nil
	}
	paths := make(map[int64]string, len(files))
	for _, f := range files {
		paths[f.ID] = f.Path
	}
	return observed.Hotness(observed.Resolve(syms, paths, calls).Edges)
}
