package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/missed"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
)

func newMissedCmd(g *Global) *cobra.Command {
	var (
		kindFilter string
		limit      int
		failOn     string
	)

	cmd := &cobra.Command{
		Use:   "blindspots",
		Short: "Detect code intelligence blindspots and hidden risks",
		Long: `Audits the index for blindspots:
  - Unresolved external and internal calls
  - Untested critical entrypoints with high fan-in
  - Unmapped HTTP endpoints lacking handler definitions
  - Orphan database tables declared but unused, or used but undefined
  - Missing configuration declarations read in code (crash risk)
  - Partially parsed or errored source files

Examples:
  graphlume blindspots
  graphlume blindspots --kind unresolved_call
  graphlume blindspots --json
  graphlume blindspots --fail-on high    # exit 1 in CI when a high-severity blindspot exists`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			// Validated before the index is opened: a mistyped --kind would
			// filter everything out and print "no blindspots detected", which
			// reads as a clean bill of health.
			if kindFilter != "" && !validBlindspotKind(kindFilter) {
				return fmt.Errorf("--kind %q: want one of %s", kindFilter, strings.Join(blindspotKinds(), ", "))
			}
			if failOn != "" && blindspotSeverityRank(failOn) == 0 {
				return fmt.Errorf("--fail-on %q: want high, medium or low", failOn)
			}
			out := cmd.OutOrStdout()
			db, err := openReadOnly(ctx, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()

			reg := registry.New(db)
			currentRun, err := reg.CurrentRun(ctx)
			if err != nil {
				return fmt.Errorf("read current index run: %w", err)
			}
			if currentRun == nil {
				return fmt.Errorf("index is empty: run 'graphlume index' first")
			}

			gr := graph.New(db)
			caps := capability.NewDeps(reg, gr)
			detector := missed.NewDetector(reg, caps)

			stopDetect := busy(cmd.OutOrStdout(), g, "Looking for blind spots across the index")
			rep, err := detector.Detect(ctx, currentRun.ID, missed.Options{
				MaxItemsPerKind: limit,
			})
			stopDetect()
			if err != nil {
				return fmt.Errorf("blindspot detection: %w", err)
			}

			// Filter by kind if specified
			if kindFilter != "" {
				filtered := make([]missed.Blindspot, 0, len(rep.Blindspots))
				rep.ByKind = make(map[missed.BlindspotKind]int)
				for _, b := range rep.Blindspots {
					if string(b.Kind) == kindFilter {
						filtered = append(filtered, b)
						rep.ByKind[b.Kind]++
					}
				}
				rep.Blindspots = filtered
				rep.TotalBlindspots = len(filtered)
			}

			if g.JSON {
				if err := emitJSON(out, rep); err != nil {
					return err
				}
				return blindspotGate(rep.Blindspots, failOn)
			}

			// Human readable output. At a terminal it takes the layout every
			// report uses (◆ headings, severity marks, ↳ remediation); the
			// plain text below is what scripts have always read.
			if colorSupported(out) {
				writeBlindspotsTTY(out, rep, limit)
				return blindspotGate(rep.Blindspots, failOn)
			}

			// Plain text.
			fmt.Fprintf(out, "GraphLume Blindspot Report (Run %d)\n", rep.RunID)
			capped := map[missed.BlindspotKind]bool{}
			for _, k := range rep.Capped {
				capped[k] = true
			}
			if len(rep.Capped) > 0 {
				fmt.Fprintf(out, "Total Blindspots: at least %d (%d of %d categories stopped at --limit %d)\n\n",
					rep.TotalBlindspots, len(rep.Capped), len(rep.ByKind), limit)
			} else {
				fmt.Fprintf(out, "Total Blindspots: %d\n\n", rep.TotalBlindspots)
			}

			if rep.TotalBlindspots == 0 {
				fmt.Fprintln(out, noBlindspots)
				return nil
			}

			kinds := make([]string, 0, len(rep.ByKind))
			for kind := range rep.ByKind {
				kinds = append(kinds, string(kind))
			}
			sort.Strings(kinds)
			for _, kind := range kinds {
				n := rep.ByKind[missed.BlindspotKind(kind)]
				if capped[missed.BlindspotKind(kind)] {
					fmt.Fprintf(out, "%s %s: %d+ (stopped at the limit; raise --limit to count more)\n", infoMark(out), kind, n)
				} else {
					fmt.Fprintf(out, "%s %s: %d\n", infoMark(out), kind, n)
				}
			}
			fmt.Fprintln(out)

			fmt.Fprintln(out, "Top Actionable Findings:")
			for i, b := range rep.Blindspots {
				if i >= 20 {
					fmt.Fprintf(out, "... and %d more items (use --json or --limit to inspect all)\n", len(rep.Blindspots)-20)
					break
				}
				loc := ""
				if b.Path != "" {
					loc = fmt.Sprintf(" (%s:%d)", b.Path, b.Line)
				}
				fmt.Fprintf(out, "[%s] %s%s: %s\n  -> Remediation: %s\n",
					b.Severity, b.Target, loc, b.Description, b.Remediation)
			}

			return blindspotGate(rep.Blindspots, failOn)
		},
	}

	cmd.Flags().StringVar(&kindFilter, "kind", "", "Filter by blindspot kind (unresolved_call, untested_critical, unmapped_endpoint, orphan_table, missing_config, unparsed_file)")
	cmd.Flags().IntVarP(&limit, "limit", "n", 50, "Maximum blindspots to report per category")
	cmd.Flags().StringVar(&failOn, "fail-on", "", "exit non-zero when a blindspot of this severity or worse exists (high|medium|low)")
	return cmd
}

// noBlindspots is the answer when nothing was found. It claims what was looked
// for and no more: these checks do not see a call made through reflection, or
// one the index bound to the wrong definition.
const noBlindspots = "No blind spots found by these checks. That is not proof the graph is complete."

// blindspotKinds lists the kinds --kind accepts, in a stable order.
func blindspotKinds() []string {
	return []string{
		string(missed.BlindspotUnresolvedCall), string(missed.BlindspotUntestedCritical),
		string(missed.BlindspotUnmappedEndpoint), string(missed.BlindspotOrphanTable),
		string(missed.BlindspotMissingConfigDecl), string(missed.BlindspotUnparsedFile),
	}
}

func validBlindspotKind(k string) bool {
	for _, v := range blindspotKinds() {
		if v == k {
			return true
		}
	}
	return false
}

// blindspotSeverityRank orders severities; 0 means unknown.
func blindspotSeverityRank(sev string) int {
	switch sev {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

// blindspotGate turns --fail-on into an exit status. With failOn empty it
// never fails, which is the command's behaviour before the flag existed.
func blindspotGate(found []missed.Blindspot, failOn string) error {
	if failOn == "" {
		return nil
	}
	threshold := blindspotSeverityRank(failOn)
	n := 0
	for _, b := range found {
		// untested_critical is a coverage heuristic: it counts a symbol as untested
		// when no test binds to it by name, and misses tests that reach it through
		// an interface or a shared method name. It is reported, but a merge should
		// not be blocked by a measurement the tool itself calls a lower bound.
		if b.Kind == missed.BlindspotUntestedCritical {
			continue
		}
		if blindspotSeverityRank(b.Severity) >= threshold {
			n++
		}
	}
	if n > 0 {
		return fmt.Errorf("%d blindspot(s) at severity %s or worse (--fail-on %s)", n, failOn, failOn)
	}
	return nil
}

func writeBlindspotsTTY(out io.Writer, rep *missed.Report, limit int) {
	ui := NewUI(out)
	ui.Header(fmt.Sprintf("Blind spots · revision %d", rep.RunID))
	total := fmt.Sprintf("%d", rep.TotalBlindspots)
	if len(rep.Capped) > 0 {
		total = fmt.Sprintf("at least %d (%d of %d categories stopped at --limit %d)", rep.TotalBlindspots, len(rep.Capped), len(rep.ByKind), limit)
	}
	figureLine(out, "  Total:", total, "", 34)
	if rep.TotalBlindspots == 0 {
		_, _ = fmt.Fprintln(out)
		ui.Success(noBlindspots)
		return
	}
	capped := map[missed.BlindspotKind]bool{}
	for _, k := range rep.Capped {
		capped[k] = true
	}
	kinds := make([]string, 0, len(rep.ByKind))
	for kind := range rep.ByKind {
		kinds = append(kinds, string(kind))
	}
	sort.Strings(kinds)
	for i, kind := range kinds {
		n := fmt.Sprintf("%d", rep.ByKind[missed.BlindspotKind(kind)])
		note := ""
		if capped[missed.BlindspotKind(kind)] {
			n += "+"
			note = dimText("(stopped at the limit; raise --limit to count more)")
		}
		figureLine(out, "    "+treeConnector(i, len(kinds))+kind+":", n, note, 34)
	}
	_, _ = fmt.Fprintln(out)
	ui.Header("Top actionable findings")
	for i, b := range rep.Blindspots {
		if i >= 20 {
			_, _ = fmt.Fprintf(out, "  %s\n", dimText(fmt.Sprintf("… and %d more (--json or --limit lists them all)", len(rep.Blindspots)-20)))
			break
		}
		loc := ""
		if b.Path != "" {
			loc = dimText(fmt.Sprintf(" %s:%d", b.Path, b.Line))
		}
		_, _ = fmt.Fprintf(out, "  %s %s%s%s%s  %s\n", severityMark(b.Severity), ansiBold, b.Target, ansiReset, loc, b.Description)
		_, _ = fmt.Fprintf(out, "      %s↳%s %s\n", ansiCyan, ansiReset, dimText(b.Remediation))
	}
}

// severityMark is a finding's severity as the mark and colour every report
// uses: high red, medium yellow, low dim.
func severityMark(sev string) string {
	switch sev {
	case "high", "critical":
		return ansiRed + "✘ " + sev + ansiReset
	case "medium":
		return ansiYellow + "⚠ " + sev + ansiReset
	default:
		return ansiDim + "○ " + sev + ansiReset
	}
}
