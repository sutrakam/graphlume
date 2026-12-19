package cli

// Prints what GraphLume can actually do per language, in the terms a user
// cares about: can it find definitions, can it bind references, can it tell
// two same-named methods apart. The numbers come from the query maps at run
// time, so this output and the README table cannot disagree.

import (
	"fmt"
	"sort"
	"text/tabwriter"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/proofcache"

	"github.com/spf13/cobra"
)

type languageReport struct {
	Typed    []string `json:"typed"`
	Resolved []string `json:"resolved"`
	// Parsed is the definitions-only tier: a definition query exists.
	Parsed []string `json:"parsed"`
	// TextOnly lists grammars the binary carries with no definition query.
	// Files in them are indexed for full-text search and yield no symbols; the
	// index records them as skipped with reason text_only. They were counted
	// under Parsed until it was checked what a file in one of them yields.
	TextOnly []string `json:"text_only"`
	// HeuristicOnly lists languages with no compiler-backed indexer: every
	// relationship in them is graded, never exact.
	HeuristicOnly []string `json:"heuristic_only"`
	// RepoBuildOnly lists languages whose compiler indexer runs the
	// repository's own build (scip-java for Java, Kotlin and Scala): their
	// tier is the heuristic's, and exact edges need --allow-repo-build.
	RepoBuildOnly []string `json:"repo_build_only"`
	// WithDefinitions is how many languages can produce a definition at all.
	WithDefinitions int `json:"with_definitions"`
	// Total is every grammar in the binary, extractable or not.
	Total int `json:"total"`
}

// repoBuildOnlyLanguages are the grammars scip-java reads, sorted.
func repoBuildOnlyLanguages() []string {
	var out []string
	for l := range proofcache.LanguageFamily(string(indexer.LangJava)) {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

const textOnlyDescription = "no definition query: full-text search only, no symbols"

func buildLanguageReport() languageReport {
	rep := languageReport{
		Typed:         parse.LanguagesInTier(parse.TierTyped),
		Resolved:      parse.LanguagesInTier(parse.TierResolved),
		TextOnly:      parse.TextOnlyLanguages(),
		HeuristicOnly: indexer.HeuristicOnlyLanguages(),
		RepoBuildOnly: repoBuildOnlyLanguages(),
	}
	for _, l := range parse.LanguagesInTier(parse.TierParsed) {
		if parse.ExtractsDefinitions(l) {
			rep.Parsed = append(rep.Parsed, l)
		}
	}
	rep.WithDefinitions = len(rep.Typed) + len(rep.Resolved) + len(rep.Parsed)
	rep.Total = rep.WithDefinitions + len(rep.TextOnly)
	return rep
}

func newLanguagesCmd(g *Global) *cobra.Command {
	var (
		verbose bool
		format  string
	)
	cmd := &cobra.Command{
		Use:   "languages",
		Short: "Report what GraphLume can do for each language it parses",
		Long: `Languages fall into three tiers, and a fourth group that is not a tier.

  typed         definitions, imports, and receiver discrimination by arity
                or by class. References here can reach 'high' confidence.
  resolved      definitions and imports. References bind across files.
  parsed        definitions and full-text search only. No cross-file
                relationship is claimed for these.
  text only     the grammar is bundled but there is no definition query, so
                files in these languages are indexed for full-text search and
                yield no symbols.

A tier says what the parser is built to do, not how well it does it. How much
of a language's definitions and calls are actually found was measured by hand
and varies widely within every tier: see BENCHMARKS.md.

The groups are derived from what the parser can do at run time, not from a
list, so this output always matches what the binary can actually do.

--format markdown prints every language with its tier, the compiler indexer
that proves it, and the route frameworks and ORMs recognised in its files;
docs/reference/languages.md is that output.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rep := buildLanguageReport()

			// The global --json asks for JSON like every other command does;
			// an explicit --format still decides.
			if g.JSON && !cmd.Flags().Changed("format") {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			switch format {
			case "markdown":
				_, err := fmt.Fprint(cmd.OutOrStdout(), renderLanguagesMarkdown(rep))
				return err
			case "text":
			default:
				return exitUsage(fmt.Errorf("--format %q: want text or markdown (--json prints the report as JSON)", format))
			}

			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintf(w, "TIER\tCOUNT\tWHAT YOU GET\n")
			fmt.Fprintf(w, "typed\t%d\t%s\n", len(rep.Typed), parse.TierTyped.Description())
			fmt.Fprintf(w, "resolved\t%d\t%s\n", len(rep.Resolved), parse.TierResolved.Description())
			fmt.Fprintf(w, "parsed\t%d\t%s\n", len(rep.Parsed), parse.TierParsed.Description())
			fmt.Fprintf(w, "with definitions\t%d\t\n", rep.WithDefinitions)
			fmt.Fprintf(w, "text only\t%d\t%s\n", len(rep.TextOnly), textOnlyDescription)
			fmt.Fprintf(w, "total\t%d\t\n", rep.Total)
			if err := w.Flush(); err != nil {
				return err
			}

			fmt.Fprintf(cmd.OutOrStdout(), "\ntyped:    %v\n", rep.Typed)
			fmt.Fprintf(cmd.OutOrStdout(), "resolved: %v\n", rep.Resolved)
			fmt.Fprintf(cmd.OutOrStdout(), "heuristic only (no compiler-backed indexer): %v\n", rep.HeuristicOnly)
			fmt.Fprintf(cmd.OutOrStdout(), "compiler-backed only by running the repository's build (--allow-repo-build): %v\n", rep.RepoBuildOnly)
			if verbose {
				fmt.Fprintf(cmd.OutOrStdout(), "parsed:   %v\n", rep.Parsed)
				fmt.Fprintf(cmd.OutOrStdout(), "text only: %v\n", rep.TextOnly)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "\n(%d parsed-tier and %d text-only languages not listed; pass --verbose)\n",
					len(rep.Parsed), len(rep.TextOnly))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&verbose, "verbose", false, "list the parsed-tier and text-only languages too")
	cmd.Flags().StringVar(&format, "format", "text", "output format: text, or markdown for the full capability matrix")
	return cmd
}
