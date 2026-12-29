package cli

import (
	"bytes"
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/deadcode"
	"github.com/sutrakam/graphlume/internal/capability/hotspots"
	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/capability/testgap"
	"github.com/sutrakam/graphlume/internal/capability/tests"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"

	"github.com/spf13/cobra"
)

// This file holds the terminal commands for the questions structure.go in
// internal/mcp answers for agents: unused definitions, change hotspots, a
// route between two symbols, a type's hierarchy and the tests for a symbol.
//
// Each command renders for a person. The agent form of the same answer is
// `graphlume tool call <tool>`, which returns the text an MCP client receives;
// the capability underneath is one function either way.

// ---------------------------------------------------------------- dead-code

func newDeadCodeCmd(g *Global) *cobra.Command {
	var (
		pathPrefix      string
		limit           int
		all             bool
		includeExported bool
		includeTestOnly bool
	)
	cmd := &cobra.Command{
		Use:   "dead-code",
		Short: "List definitions nothing in the index calls or references",
		Long: `Lists functions, methods and types with no caller in the index, graded by how
far that can be trusted:

  likely    unexported, cleanly parsed, and no unbound reference anywhere is
            spelled like it. Every ordinary reason for a missing caller was
            checked and ruled out.
  possible  one of those could not be ruled out. The row says which.

  graphlume dead-code
  graphlume dead-code --path internal/billing/
  graphlume dead-code --all --limit 100
  graphlume dead-code --include-exported
  graphlume dead-code --include-test-only

Only the likely tier is listed unless --all is given. The possible tier is
mostly what a static index could not bind rather than what is unused, so it is
a list to search through, not a list to act on.

A definition with no caller in the index is NOT proven unused. Reflection,
dependency injection, framework registration and code in other repositories all
reach code without a reference a static index can bind. Search for the name
before deleting anything listed here.

Tests, entry points and, unless --include-exported is given, exported
definitions are left out: an empty caller list is their normal state. Languages
the index parses without binding references (see 'graphlume languages') are not
judged at all, and the count of what that hides is printed.

A function a framework calls is never likely: a definition spelled like the
handler of an HTTP route, or one that consumes an event topic, has no caller by
construction and is graded possible with that reason.

--include-test-only adds a second, separate list: definitions that DO have
callers, every one of them in a test file. Those rows are always possible and
never likely. Code only its tests keep alive may be finished work that lost its
last caller or a helper written for the tests, and an index cannot tell which.
It is a second pass over the index, so it is off unless asked for.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			opts := deadcode.Options{
				Limit: limit, PathPrefix: pathPrefix,
				IncludeExported: includeExported, Judgeable: bindsReferences,
			}
			if includeTestOnly {
				opts.TestOnly = s.reg
			}
			// An exported definition is never better than possible, so asking
			// for them is asking for that tier.
			if !all && !includeExported {
				opts.MinCertainty = deadcode.CertaintyLikely
			}
			deps := capability.NewDeps(s.reg, graph.NewForRun(s.db, s.runID))
			rep, err := deadcode.Find(ctx, deps, s.reg, s.runID, opts)
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			renderDeadCode(cmd.OutOrStdout(), rep, includeExported, all || includeExported)
			if rep.TestOnly != nil {
				renderTestOnly(cmd.OutOrStdout(), rep.TestOnly, includeExported)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&pathPrefix, "path", "", "only report definitions in files under this path prefix")
	cmd.Flags().IntVarP(&limit, "limit", "n", deadcode.DefaultLimit, "maximum candidates to list")
	cmd.Flags().BoolVar(&all, "all", false, "also list candidates graded possible")
	cmd.Flags().BoolVar(&includeExported, "include-exported", false, "also list exported definitions (implies --all)")
	cmd.Flags().BoolVar(&includeTestOnly, "include-test-only", false,
		"also list, separately, definitions whose every caller is in a test file (always possible)")
	return cmd
}

// textCheckNote says how far the likely count can be trusted.
func textCheckNote(rep *deadcode.Report) string {
	if rep.LikelyUnchecked == 0 {
		return fmt.Sprintf("Every candidate the graph graded likely was also checked against the indexed "+
			"source text (%d checked), so the likely count is what survived both.", rep.TextChecked)
	}
	return fmt.Sprintf("Every row shown as likely was also checked against the indexed source text "+
		"(%d checked). %d more were graded likely from the graph alone and not checked, so the likely "+
		"count is an upper bound. Narrow with --path to check them.", rep.TextChecked, rep.LikelyUnchecked)
}

func renderDeadCode(out io.Writer, rep *deadcode.Report, includeExported, showingPossible bool) {
	total := rep.Likely + rep.Possible
	switch {
	case total == 0:
		fmt.Fprintln(out, "No unreferenced definitions found.")
	case len(rep.Candidates) == 0:
		fmt.Fprintf(out, "%d definition(s) have no caller in the index: %d likely unused, %d possibly.\n\n",
			total, rep.Likely, rep.Possible)
		fmt.Fprintln(out, "Nothing is graded likely unused.")
		if !showingPossible && rep.Possible > 0 {
			fmt.Fprintf(out, "Pass --all to list the %d possible candidate(s); most are uses the index could not bind.\n", rep.Possible)
		}
		fmt.Fprintf(out, "\n%s\n", wrapText(textCheckNote(rep), 100))
	default:
		fmt.Fprintf(out, "%d definition(s) have no caller in the index: %d likely unused, %d possibly.\n\n",
			total, rep.Likely, rep.Possible)
		usedReasons := map[deadcode.Reason]bool{}
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		fmt.Fprintln(tw, "CERTAINTY\tKIND\tSYMBOL\tLOCATION\tLINES\tWHY IT IS NOT CERTAIN")
		for _, c := range rep.Candidates {
			why := "-"
			if len(c.Reasons) > 0 {
				parts := make([]string, 0, len(c.Reasons))
				for _, r := range c.Reasons {
					parts = append(parts, r.Label())
					usedReasons[r] = true
				}
				why = strings.Join(parts, "; ")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s:%d\t%d\t%s\n",
				c.Certainty, c.Kind, c.Name, c.Path, c.Line, c.Lines(), why)
		}
		_ = tw.Flush()
		shown := rep.Likely
		if showingPossible {
			shown = total
		}
		if len(rep.Candidates) < shown {
			fmt.Fprintf(out, "\nShowing %d of %d, most certain and largest first. Raise --limit or narrow with --path.\n",
				len(rep.Candidates), shown)
		} else if !showingPossible && rep.Possible > 0 {
			fmt.Fprintf(out, "\n%d more are graded possible; pass --all to list them.\n", rep.Possible)
		}
		// The table cell holds a label; the sentence behind each label used
		// above is printed once, here.
		first := true
		for _, r := range deadcode.Reasons() {
			if !usedReasons[r] {
				continue
			}
			if first {
				fmt.Fprintln(out)
				first = false
			}
			fmt.Fprintf(out, "  %s: %s.\n", r.Label(), r.Text())
		}
		fmt.Fprintf(out, "\n%s\n", wrapText(textCheckNote(rep), 100))
	}

	fmt.Fprintln(out)
	if n := rep.Skipped - rep.SkippedUnjudged; n > 0 {
		what := "tests, entry points and exported definitions (--include-exported lists the last)"
		if includeExported {
			what = "tests and entry points"
		}
		fmt.Fprintf(out, "Left out as expected: %d %s.\n", n, what)
	}
	if rep.SkippedUnjudged > 0 {
		fmt.Fprintf(out, "Not judged: %d definition(s) in %s. The index parses those languages without "+
			"binding references, so every definition in them would look unused.\n",
			rep.SkippedUnjudged, strings.Join(rep.UnjudgedLangs, ", "))
	}
	if rep.EntryPoints > 0 {
		fmt.Fprintf(out, "Entry points: %d of the possible candidate(s) are spelled like a route's handler or "+
			"consume an event topic. A framework calls such a function without a call expression, so they "+
			"are never graded likely.\n", rep.EntryPoints)
	}
	if rep.Completeness.Truncated {
		fmt.Fprintf(out, "TRUNCATED: %s.\n", rep.Completeness.TruncatedReason)
	}
	if rs := rep.Completeness.Resolution; rs.Total > 0 && rep.Completeness.BindingRate < capability.CoverageFloor {
		fmt.Fprintf(out, "\nCOVERAGE TOO LOW: only %.0f%% of the references that name something this index "+
			"defines are bound. Most of this list is more likely unbound than unused. Run 'graphlume resolve' first.\n",
			100*rep.Completeness.BindingRate)
	}
	fmt.Fprintf(out, "\n%s\n", wrapText(deadcode.Limits, 100))
}

// renderTestOnly prints the second finding under its own heading, after
// everything about the first, so neither its rows nor its counts can be read
// as unused code.
func renderTestOnly(out io.Writer, to *deadcode.TestOnlyReport, includeExported bool) {
	fmt.Fprintln(out)
	fmt.Fprintln(out, "REACHED ONLY FROM TESTS")
	if to.TestFiles == 0 {
		fmt.Fprintln(out, "The index holds no file it recognises as a test, so no definition can have all "+
			"its callers in one. This is not a finding of none.")
		return
	}
	if to.Found == 0 {
		fmt.Fprintln(out, "No definition has callers only in test files.")
	} else {
		fmt.Fprintf(out, "%d definition(s) have callers, every one of them in a test file. All are graded "+
			"possible, never likely.\n\n", to.Found)
		usedReasons := map[deadcode.Reason]bool{}
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		fmt.Fprintln(tw, "CERTAINTY\tKIND\tSYMBOL\tLOCATION\tLINES\tTEST REFS\tWHY IT IS NOT CERTAIN")
		for _, c := range to.Candidates {
			parts := make([]string, 0, len(c.Reasons))
			for _, r := range c.Reasons {
				parts = append(parts, r.Label())
				usedReasons[r] = true
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s:%d\t%d\t%d\t%s\n",
				c.Certainty, c.Kind, c.Name, c.Path, c.Line, c.Lines(), c.TestReferences, strings.Join(parts, "; "))
		}
		_ = tw.Flush()
		if len(to.Candidates) < to.Found {
			fmt.Fprintf(out, "\nShowing %d of %d, confirmed against the source text first, then largest first. "+
				"Raise --limit or narrow with --path.\n", len(to.Candidates), to.Found)
		}
		fmt.Fprintln(out)
		for _, r := range deadcode.Reasons() {
			if usedReasons[r] {
				fmt.Fprintf(out, "  %s: %s.\n", r.Label(), r.Text())
			}
		}
		fmt.Fprintf(out, "\n%s\n", wrapText(testOnlyCheckNote(to), 100))
	}

	fmt.Fprintln(out)
	if n := to.Skipped - to.SkippedUnjudged; n > 0 {
		what := "exported definitions (--include-exported lists them) and definitions named like an entry point"
		if includeExported {
			what = "definitions named like an entry point"
		}
		fmt.Fprintf(out, "Left out as expected: %d %s.\n", n, what)
	}
	if to.SkippedUnjudged > 0 {
		fmt.Fprintf(out, "Not judged: %d definition(s) in languages the index parses without binding references.\n",
			to.SkippedUnjudged)
	}
	if to.EntryPoints > 0 {
		fmt.Fprintf(out, "Entry points left out: %d route handler(s) or event consumer(s) whose only call "+
			"expressions are in tests. A framework calls them; their tests do not keep them alive.\n", to.EntryPoints)
	}
	if to.Truncated {
		fmt.Fprintf(out, "TRUNCATED: %s.\n", to.TruncatedReason)
	}
	fmt.Fprintf(out, "\n%s\n", wrapText(deadcode.TestOnlyLimits, 100))
}

// testOnlyCheckNote says how far the test-only count can be trusted.
func testOnlyCheckNote(to *deadcode.TestOnlyReport) string {
	note := fmt.Sprintf("%d of them were checked against the indexed source text", to.TextChecked)
	if to.NameElsewhere > 0 {
		note += fmt.Sprintf("; %d have their name in code that is not a test, which is either a production "+
			"use the graph has no edge for (a function passed as a value, a type used without a call) or "+
			"an unrelated identifier spelled the same. Those are listed last", to.NameElsewhere)
	}
	note += "."
	if unchecked := to.Found - to.TextChecked; unchecked > 0 {
		note += fmt.Sprintf(" %d more were found from the graph alone and not checked, so the total is an "+
			"upper bound. Narrow with --path to check them.", unchecked)
	}
	return note
}

// ---------------------------------------------------------------- hotspots

func newHotspotsCmd(g *Global) *cobra.Command {
	var (
		pathPrefix   string
		limit        int
		commits      int
		includeTests bool
		allFiles     bool
	)
	cmd := &cobra.Command{
		Use:   "hotspots",
		Short: "Rank files by how often they change against how much code they hold",
		Long: `Ranks files by change frequency x size over recent git history, and lists for
each the files usually committed with it.

  graphlume hotspots
  graphlume hotspots --path internal/ --commits 1000
  graphlume hotspots --json

A large file nobody touches costs nothing, and neither does a three-line file
touched daily. The files that cost are in both sets, and this is the list of
them. SCORE is relative to this repository and this commit window: it orders
the list and is not a quality measurement.

CHANGES WITH names the files most often committed together with each hotspot.
When no call or import connects two of them, that is a dependency no static
analysis can see, 'graphlume impact' included. Check those files when you change
the hotspot.

Size is the file's size on disk, used as a proxy for how much there is to
understand; it is not a complexity metric. Commits touching more than 30 files
are left out of CHANGES WITH, because a formatting sweep couples everything to
everything. Test files are left out unless --include-tests is given, and files
with no definitions (bundled assets, generated text, data) unless --all-files.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			hist := openHistory(g)
			rep, err := hotspots.Rank(ctx, hotspotHistory{hist}, s.reg, s.runID, hotspots.Options{
				Limit: limit, CommitWindow: commits, PathPrefix: pathPrefix, IncludeTests: includeTests,
				IncludeNonCode: allFiles,
			})
			if err != nil {
				return err
			}
			if hist.note != "" {
				rep.Notes = append([]string{strings.TrimSuffix(hist.note, " The blast radius below is still the index's.")}, rep.Notes...)
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			renderHotspots(cmd.OutOrStdout(), rep)
			return nil
		},
	}
	cmd.Flags().StringVar(&pathPrefix, "path", "", "only rank files under this path prefix")
	cmd.Flags().IntVarP(&limit, "limit", "n", hotspots.DefaultLimit, "maximum files to list")
	cmd.Flags().IntVar(&commits, "commits", hotspots.DefaultCommitWindow, "how many recent commits to read")
	cmd.Flags().BoolVar(&includeTests, "include-tests", false, "also rank test files")
	cmd.Flags().BoolVar(&allFiles, "all-files", false, "also rank files with no definitions (assets, generated text, data)")
	return cmd
}

func renderHotspots(out io.Writer, rep *hotspots.Report) {
	if len(rep.Hotspots) == 0 {
		fmt.Fprintln(out, "No hotspots to rank.")
	} else {
		fmt.Fprintf(out, "Hotspots from the last %d commit(s), touching %d indexed file(s).\n\n",
			rep.CommitsRead, rep.FilesChanged)
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		fmt.Fprintln(tw, "SCORE\tFILE\tCOMMITS\tSIZE\tSYMBOLS\tINBOUND\tLAST CHANGED\tCHANGES WITH")
		for _, h := range rep.Hotspots {
			last := "-"
			if h.LastChanged > 0 {
				last = time.Unix(h.LastChanged, 0).UTC().Format("2006-01-02")
			}
			with := "-"
			if len(h.ChangesWith) > 0 {
				parts := make([]string, 0, len(h.ChangesWith))
				for _, p := range h.ChangesWith {
					parts = append(parts, fmt.Sprintf("%s (%.0f%%)", p.Path, 100*p.Share))
				}
				with = strings.Join(parts, ", ")
			}
			fmt.Fprintf(tw, "%d\t%s\t%d\t%s\t%d\t%d\t%s\t%s\n",
				h.Score, h.Path, h.Commits, humanBytes(h.Size), h.Symbols, h.Dependents, last, with)
		}
		_ = tw.Flush()
	}
	for _, n := range rep.Notes {
		fmt.Fprintf(out, "\n%s\n", wrapText(n, 100))
	}
}

// ---------------------------------------------------------------- path

func newPathCmd(g *Global) *cobra.Command {
	var (
		fromPath, toPath string
		maxDepth         int
		maxPaths         int
		diagram          string
	)
	cmd := &cobra.Command{
		Use:   "path <from> <to>",
		Short: "Show how one symbol reaches another, hop by hop",
		Long: `Finds the chains of calls and references from one symbol to another.

  graphlume path handleCallback saveTransaction
  graphlume path Execute openReadOnly --max-depth 8

Each hop is printed with the file and line that evidences it and the confidence
of that one relationship. A route is as trustworthy as its weakest hop.

The shortest routes are shown, unless a longer route is stronger on every hop
(a chain the compiler proved behind a one-hop name match): then the shortest of
those stronger routes are shown, and the shorter, weaker ones are counted with
their confidence. --max-depth set to the shorter length lists them.

"No route found" is not proof of independence:
a route passes only through relationships the index bound, so one unresolved
call, an interface dispatch or a callback anywhere along the way breaks it.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if maxDepth < 1 || maxPaths < 1 {
				return errors.New("--max-depth and --max-paths must be at least 1")
			}
			if err := checkDiagramFormat(diagram); err != nil {
				return err
			}
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			_, fromAll, err := resolveTarget(ctx, s, strings.TrimSpace(args[0]), fromPath)
			if err != nil {
				return err
			}
			_, toAll, err := resolveTarget(ctx, s, strings.TrimSpace(args[1]), toPath)
			if err != nil {
				return err
			}
			// The trace tool's choice among same-named definitions.
			from, to := preferKinds(fromAll, preferCallable), preferKinds(toAll, preferCallable)

			// The strongest routes, as the trace tool lists them: a short
			// route through a guess does not stand in for a longer proven one.
			set, err := graph.NewForRun(s.db, s.runID).PathsStrongest(ctx, from.ID, to.ID, maxPaths, maxDepth, nil, "", nil)
			if err != nil {
				return fmt.Errorf("path search: %w", err)
			}
			routes := set.Paths
			// shorter describes the weaker, shorter routes passed over.
			var shorter map[string]any
			if w := set.Weaker; set.Floor != "" && w != nil && len(w.Paths) > 0 {
				shorter = map[string]any{"hops": len(w.Paths[0]) - 1, "routes": w.Total, "confidence": string(w.Strongest)}
			}

			type hop struct {
				From       string `json:"from"`
				To         string `json:"to"`
				Kind       string `json:"kind"`
				Confidence string `json:"confidence"`
				Source     string `json:"source"`
				File       string `json:"evidence_file"`
				Line       int    `json:"evidence_line"`
			}
			var rendered [][]hop
			for _, route := range routes {
				var hops []hop
				for i := 0; i+1 < len(route); i++ {
					e, ok, err := s.reg.EdgeBetween(ctx, s.runID, route[i], route[i+1])
					if err != nil {
						return err
					}
					if !ok {
						continue
					}
					hops = append(hops, hop{From: e.SrcName, To: e.DstName, Kind: e.Kind,
						Confidence: e.Confidence, Source: e.Source, File: e.EvidenceFile, Line: e.EvidenceLine})
				}
				rendered = append(rendered, hops)
			}

			if diagram != "" {
				var edges []diagramEdge
				for _, route := range rendered {
					for _, h := range route {
						edges = append(edges, diagramEdge{From: h.From, To: h.To, Kind: h.Kind, Confidence: h.Confidence})
					}
				}
				return writeDiagram(cmd.OutOrStdout(), diagram, from.Name+" to "+to.Name, edges)
			}
			if g.JSON {
				doc := map[string]any{
					"index_revision": s.runID,
					"from":           map[string]any{"name": from.Name, "path": from.FilePath, "line": from.StartLine},
					"to":             map[string]any{"name": to.Name, "path": to.FilePath, "line": to.StartLine},
					"max_depth":      maxDepth,
					"routes":         rendered,
				}
				if shorter != nil {
					doc["shorter_weaker"] = shorter
				}
				return emitJSON(cmd.OutOrStdout(), doc)
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s (%s:%d)  ->  %s (%s:%d)\n\n",
				from.Name, from.FilePath, from.StartLine, to.Name, to.FilePath, to.StartLine)
			if len(rendered) == 0 {
				fmt.Fprintf(out, "No route found within %d hop(s).\n\n", maxDepth)
				fmt.Fprintln(out, wrapText("This is not proof that none exists. A route passes only through "+
					"relationships the index bound, so one unresolved call, an interface dispatch or a "+
					"callback along the way breaks it. Try 'graphlume callers "+to.Name+"' and 'graphlume callees "+
					from.Name+"' to see where the two halves stop.", 100))
				fmt.Fprintf(out, "\n%s\n", emptyCaveat(ctx, s))
			}
			for i, hops := range rendered {
				fmt.Fprintf(out, "Route %d (%d hop(s)):\n", i+1, len(hops))
				tw := tabwriter.NewWriter(out, 2, 8, 2, ' ', 0)
				for j, h := range hops {
					fmt.Fprintf(tw, "  %d.\t%s\t-%s->\t%s\t%s:%d\t%s (%s)\n",
						j+1, h.From, strings.ToLower(h.Kind), h.To, h.File, h.Line, h.Confidence, h.Source)
				}
				_ = tw.Flush()
				fmt.Fprintln(out)
			}
			switch {
			case shorter != nil:
				fmt.Fprintln(out, wrapText(fmt.Sprintf("These are the shortest routes whose every hop is %s or better. "+
					"%d shorter route(s) of %d hop(s) also exist at %s confidence and are not shown; --max-depth %d lists them.",
					set.Floor, shorter["routes"], shorter["hops"], shorter["confidence"], shorter["hops"]), 100))
			case set.Floor != "":
				fmt.Fprintln(out, wrapText(fmt.Sprintf("These are the shortest routes whose every hop is %s or better; "+
					"a shorter, weaker one may exist.", set.Floor), 100))
			case len(rendered) > 0:
				fmt.Fprintln(out, "Only shortest routes are shown; longer ones may exist.")
			}
			reportAmbiguity(out, fromAll, from.Name)
			reportAmbiguity(out, toAll, to.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&fromPath, "from-path", "", "disambiguate <from> by file path substring")
	cmd.Flags().StringVar(&toPath, "to-path", "", "disambiguate <to> by file path substring")
	cmd.Flags().IntVar(&maxDepth, "max-depth", 6, "longest route to look for, in hops")
	cmd.Flags().IntVar(&maxPaths, "max-paths", 3, "maximum shortest routes to print")
	cmd.Flags().StringVar(&diagram, "diagram", "", "print the routes as a diagram instead: mermaid, dot or html")
	return cmd
}

// ---------------------------------------------------------------- implementations

func newImplementationsCmd(g *Global) *cobra.Command {
	var (
		path          string
		limit         int
		minConfidence string
		directOnly    bool
		atLine        int
	)
	cmd := &cobra.Command{
		Use:   "implementations <name>",
		Short: "Show what implements or extends a type, and what it implements or extends",
		Long: `Lists a type's hierarchy in both directions.

  graphlume implementations Store
  graphlume implementations PaymentGateway --min-confidence high

Use it before changing an interface, an abstract method or a base class, when
the callers of the declaration are not the whole story.

The types listed are every type that reaches the target through extends and
implements edges, direct ones first, each with its depth. --direct-only lists
the ones that name the target themselves.

Only DECLARED relationships are visible from syntax: extends, implements, an
embedded type. A Go type that satisfies an interface without naming it appears
only after 'graphlume scip import'. An empty list means none declared, not none
exist.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("name must not be empty")
			}
			filter := registry.EdgeFilter{
				Kinds: []string{string(model.EdgeImplements), string(model.EdgeExtends)},
			}
			if minConfidence != "" {
				filter.MinConfidence = model.Confidence(minConfidence)
				if !filter.MinConfidence.Valid() {
					return fmt.Errorf("--min-confidence %q: want exact, high, medium or low", minConfidence)
				}
			}
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			_, all, err := resolveTarget(ctx, s, name, path)
			if err != nil {
				return err
			}
			if atLine > 0 {
				all = slices.DeleteFunc(all, func(h registry.SymbolHit) bool { return h.StartLine != atLine })
				if len(all) == 0 {
					return classed(errNotFound, fmt.Errorf("no definition of %q starts on line %d of the files --path selects", name, atLine))
				}
			}
			// The implementations tool's choice among same-named definitions.
			target := preferKinds(all, preferType)
			agentArgs := relationshipArgs(name, path, minConfidence, limit)
			if directOnly {
				agentArgs["direct_only"] = true
			}
			if atLine > 0 {
				agentArgs["line"] = atLine
			}
			line := askAboutTarget(ctx, g, "implementations", agentArgs, target.FilePath, target.StartLine)
			if line.refused() && !g.JSON {
				// The name has no type: the tool says so and answered for
				// nothing, and a table of zeros under it would answer for the
				// constructor it refused.
				line.print(cmd.OutOrStdout())
				return nil
			}
			subs, err := s.reg.SubtypeClosure(ctx, s.runID, target.ID, filter, directOnly, limit, 0)
			if err != nil {
				return fmt.Errorf("relationship lookup: %w", err)
			}
			subtypes := subs.Hits
			supertypes, err := s.reg.OutgoingEdges(ctx, s.runID, target.ID, limit, filter)
			if err != nil {
				return fmt.Errorf("relationship lookup: %w", err)
			}

			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"name": name, "index_revision": s.runID,
					"summary": jsonSummary(line, all, name, target),
					"target": map[string]any{
						"id": target.ID, "kind": target.Kind, "path": target.FilePath, "line": target.StartLine,
					},
					"ambiguous":  len(all) > 1,
					"candidates": candidatesJSON(all),
					"subtypes":   subtypes,
					"supertypes": supertypes,
				})
			}

			out := cmd.OutOrStdout()
			announceAmbiguity(out, all, name, target)
			line.print(out)
			fmt.Fprintf(out, "%s (%s) at %s:%d\n", target.Name, target.Kind, target.FilePath, target.StartLine)
			section := func(title string, edges []registry.EdgeHit, incoming bool, depths []int, total int) {
				fmt.Fprintf(out, "\n%s (%d", title, total)
				if len(edges) < total {
					fmt.Fprintf(out, ", %d shown; raise --limit", len(edges))
				}
				fmt.Fprintln(out, ")")
				if len(edges) == 0 {
					fmt.Fprintln(out, "  none declared")
					return
				}
				tw := tabwriter.NewWriter(out, 2, 8, 2, ' ', 0)
				for i, e := range edges {
					other := e.DstName
					if incoming {
						other = e.SrcName
					}
					via := ""
					if depths != nil && depths[i] > 1 {
						via = fmt.Sprintf("  depth %d, via %s", depths[i], e.DstName)
					}
					fmt.Fprintf(tw, "  %s\t%s\t%s:%d\t%s (%s)%s\n",
						strings.ToLower(e.Kind), other, e.EvidenceFile, e.EvidenceLine, e.Confidence, e.Source, via)
				}
				_ = tw.Flush()
			}
			edges := make([]registry.EdgeHit, len(subtypes))
			depths := make([]int, len(subtypes))
			for i, h := range subtypes {
				edges[i], depths[i] = h.EdgeHit, h.Depth
				if h.Depth > 1 {
					// The path's weakest link, not the last edge: a type reached
					// through a guess is not reported more strongly than the guess.
					edges[i].Confidence = string(h.PathConfidence)
				}
			}
			section("Implemented or extended by", edges, true, depths, subs.Total)
			section("Implements or extends", supertypes, false, nil, len(supertypes))
			if len(subtypes) == 0 && len(supertypes) == 0 {
				fmt.Fprintf(out, "\n%s\n", emptyCaveat(ctx, s))
			}
			reportAmbiguity(out, all, name)
			return nil
		},
	}
	cmd.Flags().StringVar(&path, "path", "", "disambiguate by file path substring")
	cmd.Flags().IntVar(&atLine, "line", 0, "disambiguate by the line the definition starts on")
	cmd.Flags().IntVarP(&limit, "limit", "n", 100, "maximum relationships to report in each direction")
	cmd.Flags().StringVar(&minConfidence, "min-confidence", "",
		"drop edges below this confidence (exact, high, medium, low)")
	cmd.Flags().BoolVar(&directOnly, "direct-only", false,
		"list only the types that extend or implement the target themselves")
	return cmd
}

// ---------------------------------------------------------------- tests

func newTestsCmd(g *Global) *cobra.Command {
	var minConfidence, path string
	var gaps, selectTests bool
	var selBase, selEvidence string
	var limit, offset int
	cmd := &cobra.Command{
		Use:   "tests <symbol>",
		Short: "Find the tests that reach a symbol",
		Long: `Lists the tests that exercise a symbol, and says how each was found.

  graphlume tests updateStatus
  graphlume tests TransactionService --min-confidence high

A test found through a recorded call edge is evidence the test runs the code. A
test found by its name or by sitting beside the source file is a convention, and
the SIGNAL column says which you have. Run the first kind first.

"No tests found" is reported as a finding and still not as proof: a test that
reaches the symbol through an unresolved reference is one the index cannot see.

The Run block names the smallest commands that run those tests: go test -run
per package, pytest -k, Jest or Vitest by file, Maven -Dtest and Gradle --tests.
Tests found by different signals get different commands, each labelled.

--gaps answers the other half: what changing the symbol reaches that no test
was found for, as a queue. The gaps with the most compiler-proven callers come
first, then (when history can be read) the ones in the files that change most,
then by file and line.

--select takes no symbol and picks the tests a CI run should execute for the
commits since --base: the selection rules (.graphlume-select.yml) are read from
the merge base, so the change cannot weaken them; --evidence names a coverage
map that is used only when it was measured at the merge base and matches its
SHA-256 digest; a test the evidence does not cover is uncertain and always
selected.

To find the tests for everything a change touches, use 'graphlume impact'.`,
		Args: func(cmd *cobra.Command, args []string) error {
			if sel, _ := cmd.Flags().GetBool("select"); sel {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if selectTests {
				return runTestsSelect(cmd, g, selBase, selEvidence)
			}
			ctx := cmd.Context()
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("symbol must not be empty")
			}
			var opts tests.Options
			if minConfidence != "" {
				opts.MinConfidence = model.Confidence(minConfidence)
				if !opts.MinConfidence.Valid() {
					return fmt.Errorf("--min-confidence %q: want exact, high, medium or low", minConfidence)
				}
			}
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()
			if name, err = targetName(ctx, s, name, path); err != nil {
				return err
			}

			deps := capability.NewDeps(s.reg, graph.NewForRun(s.db, s.runID))
			if gaps {
				return runTestGaps(cmd, g, deps, s, name, opts)
			}
			opts.CheckValueUse = true
			rep, err := tests.FindTestsWith(ctx, deps, s.runID, name, opts)
			if err != nil {
				if errors.Is(err, capability.ErrTargetNotFound) {
					return classed(errNotFound, fmt.Errorf("no symbol named %q in the index\n%s", name, absenceDiagnosis(ctx, s, name)))
				}
				return err
			}
			runnable, helpers := splitRunnableCLI(rep.Tests)
			plan := tests.MinimalCommands(runnable, tests.RootWorkspace(g.Config().RepoRoot))
			pageLimit := limit
			allRows := cmd.Flags().Changed("limit") && limit == 0
			if !allRows && pageLimit <= 0 {
				pageLimit = capability.DefaultAnswerItems
			}
			if g.JSON {
				// runnable is the total the tests tool states; tests also lists
				// the helpers in test files, which a runner does not run.
				// The default JSON path pages the same way the table does.
				// --limit 0 is the machine consumer asking for every row.
				shown := runnable
				truncated := false
				if !allRows {
					shown, _, truncated = capability.Page(runnable, offset, pageLimit)
				}
				rep.Tests = append(append([]tests.TestHit{}, shown...), helpers...)
				return emitJSON(cmd.OutOrStdout(), struct {
					tests.TestReport
					Runnable  int            `json:"runnable"`
					Helpers   int            `json:"helpers"`
					Returned  int            `json:"returned"`
					Offset    int            `json:"offset"`
					Truncated bool           `json:"truncated"`
					Plan      tests.TestPlan `json:"plan"`
				}{rep, len(runnable), len(helpers), len(shown), offset, truncated, plan})
			}
			testArgs := map[string]any{"symbol": name}
			if minConfidence != "" {
				testArgs["min_confidence"] = minConfidence
			}
			line := askAboutTarget(ctx, g, "tests", testArgs, rep.Target.FilePath, rep.Target.Line)

			out := cmd.OutOrStdout()
			line.print(out)
			fmt.Fprintf(out, "%s at %s\n\n", rep.Target.Name, rep.Target.FilePath)
			if len(rep.Tests) == 0 {
				if !rep.ValueUse.Settled() {
					// "No tests found" is the tool's own NOT KNOWN here: the name
					// occurs where no call is recorded, and a test that reaches the
					// symbol through a function passed as a value leaves no edge.
					fmt.Fprintf(out, "No tests found for %s, and whether one reaches it is not known "+
						"(the first line says why).\n\n%s\n", rep.Target.Name, emptyCaveat(ctx, s))
					return nil
				}
				fmt.Fprintf(out, "No tests found for %s.\n\n%s\n", rep.Target.Name, emptyCaveat(ctx, s))
				return nil
			}
			// Helpers in test files (_create, _make_task_at) reach the symbol
			// too, but a runner never runs them, so they are not tests to
			// run: listed apart, as tests does, rather than under TEST.
			shown := runnable
			pageTruncated := false
			if !allRows {
				shown, _, pageTruncated = capability.Page(runnable, offset, pageLimit)
			}
			var table bytes.Buffer
			render := func(rows []tests.TestHit) {
				table.Reset()
				tw := tabwriter.NewWriter(&table, 0, 8, 2, ' ', 0)
				fmt.Fprintln(tw, "TEST\tFILE\tKIND\tSIGNAL\tCONFIDENCE")
				for _, t := range rows {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", t.Name, t.FilePath, t.Kind, t.Strongest, t.Confidence)
				}
				_ = tw.Flush()
			}
			render(shown)
			if fitted, dropped := capability.FitPrefix(shown, capability.DefaultAnswerBytes, func(rows []tests.TestHit) int {
				render(rows)
				return table.Len()
			}); dropped > 0 {
				shown = fitted
				pageTruncated = true
				render(shown)
			}
			if _, err := out.Write(table.Bytes()); err != nil {
				return err
			}
			if pageTruncated || offset > 0 {
				from := offset + 1
				to := offset + len(shown)
				if len(shown) == 0 {
					from, to = 0, 0
				}
				fmt.Fprintf(out, "Rows %d-%d of %d. Next: graphlume tests %s --offset %d\n",
					from, to, len(runnable), name, offset+len(shown))
			}
			dispatched := 0
			for _, t := range runnable {
				if t.Strongest == tests.SignalDispatch {
					dispatched++
				}
			}
			if dispatched > 0 {
				fmt.Fprintf(out, "\n%d test(s) to run; %d reached through a recorded call edge of medium confidence or better, %d through a method %s implements, the rest by a weaker link or by convention.\n",
					len(runnable), countProven(runnable), dispatched, rep.Target.Name)
			} else {
				fmt.Fprintf(out, "\n%d test(s) to run; %d reached through a recorded call edge of medium confidence or better, the rest by a weaker link or by convention.\n",
					len(runnable), countProven(runnable))
			}
			if weak := countWeakOnly(runnable); weak > 0 {
				fmt.Fprintf(out, "%d of them rest only on low-confidence evidence (a call bound by name alone, a loose name match or the sibling file): candidates, not coverage.\n", weak)
			}
			if len(helpers) > 0 {
				names := make([]string, 0, len(helpers))
				for _, h := range helpers {
					if len(names) == 8 {
						names = append(names, fmt.Sprintf("… %d more", len(helpers)-8))
						break
					}
					names = append(names, h.Name)
				}
				fmt.Fprintf(out, "%d helper(s) in test files also reach it and are not run on their own: %s.\n",
					len(helpers), strings.Join(names, ", "))
			}
			writeTestPlan(out, plan)
			if rep.Truncated {
				fmt.Fprintf(out, "TRUNCATED: %s.\n", rep.TruncatedReason)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&minConfidence, "min-confidence", "",
		"only follow edges at or above this confidence (exact, high, medium, low)")
	cmd.Flags().StringVar(&path, "path", "", "choose a definition by file path, as explore and callers do")
	cmd.Flags().BoolVar(&gaps, "gaps", false,
		"list what changing the symbol reaches that no test was found for, in the order to write tests")
	cmd.Flags().BoolVar(&selectTests, "select", false, "pick the tests a CI run should execute for the commits since --base (takes no symbol)")
	cmd.Flags().StringVar(&selBase, "base", "", "with --select: the branch the change is compared with (its merge base with HEAD is used)")
	cmd.Flags().StringVar(&selEvidence, "evidence", "", "with --select: a coverage map measured at the merge base, bound to it by SHA-256")
	cmd.Flags().IntVar(&limit, "limit", capability.DefaultAnswerItems, "how many tests to list (0 with --json: every row)")
	cmd.Flags().IntVar(&offset, "offset", 0, "skip this many tests before listing")
	return cmd
}

// runTestGaps prints the gap queue for name's blast radius.
func runTestGaps(cmd *cobra.Command, g *Global, deps capability.Deps, s *session, name string, opts tests.Options) error {
	ctx := cmd.Context()
	rep, err := testgap.AnalyzeWith(ctx, deps, s.runID, name, testgap.Options{
		Impact: impact.Options{MinConfidence: opts.MinConfidence},
		Tests:  opts,
	})
	if err != nil {
		if errors.Is(err, capability.ErrTargetNotFound) {
			return classed(errNotFound, fmt.Errorf("no symbol named %q in the index\n%s", name, absenceDiagnosis(ctx, s, name)))
		}
		return err
	}
	hist := openHistory(g)
	churn, err := commitsPerPath(ctx, hist, hotspots.DefaultCommitWindow)
	if err != nil {
		return err
	}
	q, err := testgap.BuildQueue(ctx, deps, s.runID, rep, testgap.QueueSignals{Churn: churn})
	if err != nil {
		return err
	}
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), struct {
			Report testgap.Report `json:"report"`
			Queue  testgap.Queue  `json:"queue"`
		}{rep, q})
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Changing %s reaches %d symbol(s); %d examined, %d with no test found, %d not examined.\n",
		rep.Target.Name, rep.Reached, rep.Examined, len(rep.Uncovered), rep.NotExamined)
	if len(q.Entries) > 0 {
		fmt.Fprintf(out, "\nWrite tests in this order (%s):\n", q.Order)
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		fmt.Fprintln(tw, "SYMBOL\tFILE\tREACH\tPROVEN CALLERS\tCHURN")
		for _, e := range q.Entries {
			proven := strconv.Itoa(e.ProvenCallers)
			if e.ProvenCallersAtLeast {
				proven += "+"
			}
			churnCol := "-"
			if q.HistoryRead {
				churnCol = strconv.Itoa(e.Churn)
			}
			fmt.Fprintf(tw, "%s\t%s:%d\t%s\t%s\t%s\n", e.Name, e.FilePath, e.Line, e.Reach, proven, churnCol)
		}
		_ = tw.Flush()
	}
	fmt.Fprintln(out)
	if q.HistoryRead {
		fmt.Fprintf(out, "History: commits per file over the last %d commits read.\n", hotspots.DefaultCommitWindow)
	} else {
		fmt.Fprintln(out, "Churn is not a key. "+strings.TrimSuffix(hist.note, " The blast radius below is still the index's."))
	}
	fmt.Fprintln(out, "Trace data: not loaded; span counts are not a key.")
	fmt.Fprintln(out, testgap.UncoveredCaveat)
	return nil
}

// commitsPerPath counts the commits that touched each path in the last
// window commits, merges left out as hotspots leaves them out. Nil when no
// history could be read, so the count is not mistaken for zero changes.
func commitsPerPath(ctx stdctx.Context, hist *gitHistory, window int) (map[string]int, error) {
	if hist.repo == nil {
		return nil, nil
	}
	commits, err := hist.Commits(ctx, window)
	if err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	churn := map[string]int{}
	for _, c := range commits {
		if c.Merge {
			continue
		}
		seen := map[string]bool{}
		for _, p := range c.Paths {
			if !seen[p] {
				seen[p] = true
				churn[p]++
			}
		}
	}
	return churn, nil
}

// writeTestPlan prints the commands that run the tests found, strongest
// signal first, each with the signal and confidence its tests share.
func writeTestPlan(out io.Writer, plan tests.TestPlan) {
	if len(plan.Commands) == 0 && len(plan.Unplanned) == 0 {
		return
	}
	fmt.Fprintln(out, "\nRun:")
	const maxRunCommandBytes = 400
	for _, c := range plan.Commands {
		line := c.CommandLine()
		if len(line) > maxRunCommandBytes {
			line = fmt.Sprintf("%s (runs other tests too: these alone take %d bytes)",
				c.Wider(maxRunCommandBytes), len(line))
		}
		fmt.Fprintf(out, "  %s\n    %d test(s), found by %s, confidence %s\n",
			line, len(c.Tests), c.Signal, c.Confidence)
	}
	shown := 0
	for _, u := range plan.Unplanned {
		if shown == 10 {
			fmt.Fprintf(out, "  %d more test(s) have no command and are run by hand\n", len(plan.Unplanned)-shown)
			break
		}
		fmt.Fprintf(out, "  %s (%s): no command written; %s\n", u.Test, u.File, u.Reason)
		shown++
	}
}

// splitRunnableCLI separates the tests a runner runs from helpers in test files.
func splitRunnableCLI(all []tests.TestHit) (runnable, helpers []tests.TestHit) {
	for _, t := range all {
		if t.Runnable {
			runnable = append(runnable, t)
		} else {
			helpers = append(helpers, t)
		}
	}
	return runnable, helpers
}

func countProven(hits []tests.TestHit) int {
	n := 0
	for _, t := range hits {
		if t.Proven() {
			n++
		}
	}
	return n
}

// countWeakOnly counts the tests no signal supports above low confidence.
func countWeakOnly(hits []tests.TestHit) int {
	n := 0
	for _, t := range hits {
		if t.WeakOnly() {
			n++
		}
	}
	return n
}
