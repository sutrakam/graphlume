package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/enrich"
)

// enrichSummary is one line for status, the next command and the MCP notes,
// or "" when there is nothing to say.
func enrichSummary(s enrich.State, ok bool) string {
	if !ok {
		return ""
	}
	done, total := s.Done()
	switch {
	case s.Running():
		line := fmt.Sprintf("running, %d of %d indexers done", done, total)
		if total > 0 && done >= total {
			line = fmt.Sprintf("importing SCIP proof into index (%d of %d indexers done)", done, total)
		} else if p := s.Pending(); len(p) > 0 {
			line += "; still running: " + strings.Join(firstStrings(p, 3), ", ")
			if len(p) > 3 {
				line += fmt.Sprintf(" and %d more", len(p)-3)
			}
		}
		return line
	case s.Interrupted():
		return fmt.Sprintf("interrupted at %d of %d indexers (its process is gone); graphlume resolve starts it again", done, total)
	case s.Phase == enrich.PhaseStopped:
		return fmt.Sprintf("stopped at %d of %d indexers", done, total)
	case s.Phase == enrich.PhaseFailed:
		return "failed: " + s.Error
	case s.Phase == enrich.PhaseDone:
		ago := time.Duration(enrich.Now().Unix()-s.Finished) * time.Second
		if total == 0 {
			return fmt.Sprintf("finished %s ago; no compiler indexer had anything to run", roundForPeople(ago).Round(time.Second))
		}
		line := fmt.Sprintf("finished %s ago, %d of %d indexers", roundForPeople(ago).Round(time.Second), total-len(s.Failed()), total)
		if f := s.Failed(); len(f) > 0 {
			line += fmt.Sprintf(", %d failed (%s)", len(f), failedList(f))
		}
		return line
	}
	return ""
}

func failedList(f []enrich.Step) string {
	parts := make([]string, 0, len(f))
	for i, st := range f {
		if i == 3 {
			parts = append(parts, fmt.Sprintf("+%d more", len(f)-3))
			break
		}
		p := st.Indexer + " on " + st.Project
		if st.Code != "" {
			p += ": " + st.Code
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "; ")
}

// enrichNeedsSetup reports whether a run skipped or failed an indexer for a
// reason `graphlume indexers install` can fix: a missing toolchain or indexer.
func enrichNeedsSetup(s enrich.State) bool {
	for _, st := range s.Steps {
		switch st.Code {
		case "toolchain_missing", "indexer_missing", "not_installed":
			return true
		}
	}
	return false
}

func newEnrichStatusCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the compiler enrichment's progress (the same detail is in graphlume status)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, ok := enrich.Load(filepath.Dir(g.DBPath()))
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), enrichStatusDoc(s, ok))
			}
			writeEnrichStatus(cmd.OutOrStdout(), s, ok)
			return nil
		},
	}
}

// enrichStatusDoc is the document `enrich status --json` prints, and the
// base of the one `--json enrich` prints.
func enrichStatusDoc(s enrich.State, ok bool) map[string]any {
	return map[string]any{"present": ok, "running": ok && s.Running(), "interrupted": ok && s.Interrupted(), "state": s}
}

func writeEnrichStatus(w io.Writer, s enrich.State, ok bool) {
	if !ok {
		_, _ = fmt.Fprintln(w, "No compiler enrichment has run for this index.")
		return
	}
	_, _ = fmt.Fprintf(w, "Compiler enrichment: %s\n", enrichSummary(s, ok))
	writeEnrichSteps(w, s, "  ", -1, colorSupported(w))
	if s.Changed > 0 {
		_, _ = fmt.Fprintf(w, "  %d file(s) changed while the indexers ran; their projects ran again.\n", s.Changed)
	}
}

// writeEnrichSteps writes one row per indexer run, each starting with prefix.
// maxDiag caps the indexer's own diagnostic lines under a row: -1 keeps the
// full view's eight, 0 leaves them out for a compact summary. color is
// decided by the caller, since w may be a tabwriter over the terminal.
func writeEnrichSteps(w io.Writer, s enrich.State, prefix string, maxDiag int, color bool) {
	if maxDiag < 0 {
		maxDiag = 8
	}
	steps := groupSkipped(s.Steps)
	for _, st := range steps {
		status := fmt.Sprintf("%-9s", st.Status)
		if color {
			status = enrichStatusMark(st.Status, st.Code) + " " + status
		}
		line := fmt.Sprintf("%s%s %s on %s", prefix, status, st.Indexer, st.Project)
		if st.Started > 0 && st.Finished == 0 {
			line += fmt.Sprintf(" (%s)", roundForPeople(time.Duration(enrich.Now().Unix()-st.Started)*time.Second))
		} else if st.Started > 0 && st.Finished >= st.Started {
			line += fmt.Sprintf(" (%s)", roundForPeople(time.Duration(st.Finished-st.Started)*time.Second))
		}
		var cost []string
		if st.Documents > 0 {
			cost = append(cost, fmt.Sprintf("%d files", st.Documents))
		}
		if st.PeakRSS > 0 {
			cost = append(cost, humanBytes(st.PeakRSS)+" peak")
		}
		if st.ImportMS > 0 {
			cost = append(cost, "import "+roundForPeople(time.Duration(st.ImportMS)*time.Millisecond).String())
		}
		if len(cost) > 0 {
			line += ", " + strings.Join(cost, ", ")
		}
		if st.Code != "" {
			line += " [" + st.Code + "]"
		}
		if st.Detail != "" && st.Status != "done" && st.Status != "reused" {
			line += ": " + st.Detail
		}
		_, _ = fmt.Fprintln(w, line)
		// What the indexer itself said, under the line that says it failed.
		for i, d := range st.Diagnostic {
			if i == maxDiag {
				_, _ = fmt.Fprintf(w, "%s    %s\n", prefix, dimIf(color, fmt.Sprintf("… %d more line(s) in graphlume enrich status --json", len(st.Diagnostic)-maxDiag)))
				break
			}
			_, _ = fmt.Fprintf(w, "%s    %s\n", prefix, dimIf(color, "│ "+d))
		}
	}
}

// enrichWaitPoll is how often `enrich wait` reads the state; a var for tests.
var enrichWaitPoll = 250 * time.Millisecond

func newEnrichWaitCmd(g *Global) *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:         "wait",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Wait for the compiler enrichment to finish",
		Long: `Waits until the background compiler enrichment that is running when it
starts ends, then prints how it ended. It waits for that one only: when a newer
enrichment has replaced it by then, it says how the one it waited for ended and
names the newer one's pid, without waiting for it.

Exit codes:
  0  it finished (some indexers may have failed; the output names them)
  1  it failed, was stopped, or its process died
  2  --timeout passed first
  3  a newer enrichment replaced it, and how it ended was not recorded

With no enrichment running it prints the last one's outcome at once and exits
by it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return waitEnrichment(cmd, filepath.Dir(g.DBPath()), timeout)
		},
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "give up after this long (0 waits until it ends)")
	return cmd
}

// waitEnrichment is `enrich wait`: it follows the enrichment running when it
// starts, by pid and start time, and ends with it. Under a stream of
// enrichments it used to wait for every one that replaced it, which is to say
// for ever.
func waitEnrichment(cmd *cobra.Command, dir string, timeout time.Duration) error {
	out := cmd.OutOrStdout()
	s, ok := enrich.Load(dir)
	if ok && !s.Running() {
		// It may have written how it ended, and exited, since the read.
		s, ok = enrich.Load(dir)
	}
	if !ok || !s.Running() {
		writeEnrichStatus(out, s, ok)
		return enrichExit(ok && (s.Phase == enrich.PhaseFailed || s.Phase == enrich.PhaseStopped || s.Interrupted()))
	}
	pid, started := s.PID, s.Started
	deadline := time.Now().Add(timeout)
	for {
		if timeout > 0 && time.Now().After(deadline) {
			_, _ = fmt.Fprintf(out, "Still running after %s: %s\n", timeout, enrichSummary(s, true))
			return &ExitCodeError{Code: exitCodeOperational, Legacy: 2, Silent: true}
		}
		select {
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case <-time.After(enrichWaitPoll):
		}
		cur, ok := enrich.Load(dir)
		switch {
		case ok && cur.Is(pid, started):
			s = cur
			if !cur.Running() {
				// As above: gone without a word only if there is still none.
				if last, ok := enrich.Load(dir); !cur.Phase.Terminal() && (!ok || !last.Is(pid, started) || last.Phase.Terminal()) {
					continue
				}
				writeEnrichStatus(out, cur, true)
				return enrichExit(cur.Phase == enrich.PhaseFailed || cur.Phase == enrich.PhaseStopped || cur.Interrupted())
			}
		case ok && cur.Previous != nil && cur.Previous.PID == pid && cur.Previous.Started == started:
			p := *cur.Previous
			_, _ = fmt.Fprintf(out, "Compiler enrichment (pid %d) %s.\n", pid, previousSummary(p))
			_, _ = fmt.Fprintln(out, replacedBy(cur))
			return enrichExit(p.Phase != enrich.PhaseDone)
		case ok:
			_, _ = fmt.Fprintf(out, "Compiler enrichment (pid %d) ended; how it ended was not recorded. %s\n", pid, replacedBy(cur))
			return &ExitCodeError{Code: 3, Silent: true}
		case !enrich.Alive(pid):
			_, _ = fmt.Fprintf(out, "Compiler enrichment (pid %d) ended, and its state is gone; how it ended is not known.\n", pid)
			return &ExitCodeError{Code: 3, Silent: true}
		}
	}
}

// enrichExit is wait's exit for an enrichment that ended: 1 when it did not
// finish, else 0.
func enrichExit(bad bool) error {
	if bad {
		return &ExitCodeError{Code: 1, Silent: true}
	}
	return nil
}

// replacedBy names the enrichment that replaced the one waited for.
func replacedBy(cur enrich.State) string {
	if cur.Running() {
		return fmt.Sprintf("It was replaced by pid %d, which is still running (%s); graphlume enrich status follows it.", cur.PID, enrichSummary(cur, true))
	}
	return fmt.Sprintf("It was replaced by pid %d, which has ended too: %s.", cur.PID, enrichSummary(cur, true))
}

// previousSummary says how a replaced enrichment ended.
func previousSummary(p enrich.Previous) string {
	switch p.Phase {
	case enrich.PhaseDone:
		if p.Indexers == 0 {
			return "finished; no compiler indexer had anything to run"
		}
		line := fmt.Sprintf("finished, %d of %d indexers", p.Indexers-p.Failed, p.Indexers)
		if p.Failed > 0 {
			line += fmt.Sprintf(", %d failed", p.Failed)
		}
		return line
	case enrich.PhaseFailed:
		return "failed: " + p.Error
	case enrich.PhaseStopped:
		return "was stopped"
	}
	return "was interrupted (its process is gone)"
}

func newEnrichStopCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:         "stop",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Stop the compiler enrichment; what it already wrote stays",
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir := filepath.Dir(g.DBPath())
			s, ok := enrich.Load(dir)
			if !ok || !s.Running() {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No compiler enrichment is running.")
				return nil
			}
			if !enrich.Owned(s.PID) {
				return fmt.Errorf("process %d named in the enrichment state is not a GraphLume enricher run by you; nothing was signalled", s.PID)
			}
			if err := enrich.Terminate(s.PID); err != nil {
				return fmt.Errorf("stop pid %d: %w", s.PID, err)
			}
			// An indexer that forked a daemon (Gradle, Maven) gets a few seconds
			// to let go of its output before it is killed (indexer.waitDelay),
			// and several may be stopping at once.
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Stopping the compiler enrichment (pid %d)...\n", s.PID)
			for i := 0; i < 300; i++ {
				// The enricher records how it ended; a process that has exited
				// can still answer kill(0) until its parent reaps it.
				if cur, ok := enrich.Load(dir); !enrich.Alive(s.PID) || (ok && cur.Phase.Terminal()) {
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Stopped. What it had written stays; graphlume resolve starts it again.")
					return nil
				}
				time.Sleep(100 * time.Millisecond)
			}
			return errors.New("asked it to stop, and it is still running after 30s")
		},
	}
}

// announceEnrichment says once, on the next command a person runs, how a
// background enrichment ended when something did not go as planned: a
// failure, a stop, an interruption. A clean finish needs no announcement;
// status shows it.
func announceEnrichment(g *Global, w io.Writer) {
	if g.Quiet || g.JSON {
		return
	}
	dir := filepath.Dir(g.DBPath())
	s, ok := enrich.Load(dir)
	if !ok || s.Announced || s.Running() {
		return
	}
	bad := s.Interrupted() || s.Phase == enrich.PhaseFailed || s.Phase == enrich.PhaseStopped || len(s.Failed()) > 0
	if !bad {
		return
	}
	// A failure is a warning, worded and marked as every command words one.
	if colorSupported(w) {
		warnLine(w, "", fmt.Sprintf("Compiler enrichment %s.", enrichSummary(s, ok)))
		nextStepLine(w, "Details:", "graphlume enrich status")
		_, _ = fmt.Fprintln(w)
	} else {
		_, _ = fmt.Fprintf(w, "Compiler enrichment %s. graphlume status has the details.\n\n", enrichSummary(s, ok))
	}
	if !s.Interrupted() {
		s.Announced = true
		_ = enrich.Save(dir, s)
	}
}

// enrichStatusMark is the coloured mark a step's status carries at a
// terminal: the same marks every other command uses for the same outcomes.
// A skip GraphLume cannot fix (an Android build) is information.
func enrichStatusMark(status, code string) string {
	switch status {
	case "done", "reused":
		return ansiGreen + "✔" + ansiReset
	case "failed":
		return ansiRed + "✘" + ansiReset
	case "degraded":
		return ansiYellow + "⚠" + ansiReset
	case "skipped":
		if code == "android" {
			return ansiCyan + "ℹ" + ansiReset
		}
		return ansiYellow + "⚠" + ansiReset
	case "running":
		return ansiCyan + "●" + ansiReset
	default:
		return ansiDim + "○" + ansiReset
	}
}

func dimIf(color bool, s string) string {
	if color {
		return dimText(s)
	}
	return s
}

// groupSkipped folds runs of identical skips (same indexer, code and reason)
// into one step naming a few of the projects and counting the rest, so
// nine Python services missing Node.js read as one line, not nine.
func groupSkipped(steps []enrich.Step) []enrich.Step {
	type key struct{ indexer, status, code, detail string }
	count := map[key]int{}
	for _, st := range steps {
		if st.Status == "skipped" {
			count[key{st.Indexer, st.Status, st.Code, st.Detail}]++
		}
	}
	var out []enrich.Step
	seen := map[key]bool{}
	for _, st := range steps {
		k := key{st.Indexer, st.Status, st.Code, st.Detail}
		n := count[k]
		if st.Status != "skipped" || n < 3 {
			out = append(out, st)
			continue
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		var names []string
		for _, o := range steps {
			if (key{o.Indexer, o.Status, o.Code, o.Detail}) == k && len(names) < 2 {
				names = append(names, o.Project)
			}
		}
		g := st
		g.Project = fmt.Sprintf("%s and %d more (%d projects)", strings.Join(names, ", "), n-len(names), n)
		out = append(out, g)
	}
	return out
}
