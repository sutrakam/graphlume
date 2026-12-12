package cli

import (
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/csvcell"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"

	"github.com/spf13/cobra"
)

// newStatsCmd summarises an audit log: what the agent tools were asked, how
// large the answers were and how often they failed.
//
// It is the person's view of the same accounting stats gives an
// agent for one live session. It needs no index and opens nothing but the file
// it is given, so it runs anywhere the log can be read.
func newStatsCmd(g *Global) *cobra.Command {
	var (
		since   string
		until   string
		slowest int
		session string
		export  string
		purge   bool
		card    bool
		days    int
		svgOut  string
	)
	cmd := &cobra.Command{
		Use:   "stats [audit-log]",
		Short: "Summarise an audit log: calls, answer sizes, time and failures per tool",
		Long: `Summarises the calls recorded in an audit log: per tool, per transport and per
day, the slowest calls, and the failure rate.

  graphlume stats .graphlume/audit.jsonl
  graphlume stats --since 2026-11-01 --slowest 20
  graphlume stats --json audit.jsonl
  tail -n 500 audit.jsonl | graphlume stats -
  graphlume stats --card --days 14 --svg card.svg .graphlume/audit.jsonl

With no file it reads the one named by $` + auditLogEnv + `. Record a log with
'graphlume serve --audit-log FILE', 'graphlume tool call ... --audit-log FILE',
or by setting that variable.

This reports what was used. It does not report a saving, because GraphLume
has no measurement that supports one.

EST. TOKENS is each answer's size in bytes divided by four, rounded up. It is
an estimate: no tokenizer is run and the true count depends on the model.

FILES THE ANSWERS NAMED, when the log carries it, is the size of the indexed
files the answers pointed at. It is an upper bound on what reading those files
whole would have cost, not a saving: an agent with search would not necessarily
have read them, and could have read parts. It is given per transport because
the counting differs: an MCP session counts a file once however many answers
name it, while each 'graphlume tool call' is a session of its own and counts
it again.

Only numbers, tool names and transports are printed: a name GraphLume does not
declare is counted under (unknown). The log itself records no call arguments,
only their shape (names, types, sizes) and a salted hash. Logs written before
1.1.0 kept names a client invented, and logs written before 1.0.1 kept the
arguments as sent; stats says when a log holds such events, and --purge-args
rewrites the file without them:

  graphlume stats --purge-args .graphlume/audit.jsonl

Stop any server writing to the log first: the file is replaced, and lines a
server appends to the old file meanwhile are not carried over. Days are UTC. --since and --until take a date (2026-11-01), an RFC 3339 time, or
a duration back from now (24h, 90m, 7d); --since is inclusive and --until
exclusive. --export csv writes the per-tool table as CSV.

Latency percentiles are read from a histogram whose buckets reach 60 s; a
percentile above that prints as >60s (60001 in --json).

--card prints a short summary sized for a screenshot: calls and failures per
tool, answer bytes and their estimated tokens, the loops and failure streaks
caught, the files the answers named (an upper bound), and how many network
requests GraphLume itself sent, which is normally 0. That count is read from
~/.graphlume/network.jsonl, where GraphLume's one download path records each
request before sending it; gh and the package managers GraphLume runs to
install an indexer count once per run, not per request, and the card says
nothing about what an agent sends elsewhere. --days N counts the last N days of calls and requests (the same as
--since Nd); without it the card covers the whole log and every recorded
request. --svg FILE also writes the card as one self-contained SVG. The card
reports no saving. One log and one ledger always give the same card.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts := devmcp.AuditSummaryOptions{Slowest: slowest, Session: strings.TrimSpace(session)}
			if slowest < 0 {
				return errors.New("--slowest must not be negative")
			}
			if err := checkCardFlags(card, days, svgOut, since, export, purge); err != nil {
				return err
			}
			if days > 0 {
				since = strconv.Itoa(days) + "d"
			}
			format := strings.ToLower(strings.TrimSpace(export))
			switch format {
			case "", "csv", "json":
			default:
				return fmt.Errorf("%w: --export %q: want csv or json", errInvalidArgument, export)
			}
			var err error
			now := time.Now().UTC()
			if opts.Since, err = parseStatsTime("--since", since, now); err != nil {
				return err
			}
			if opts.Until, err = parseStatsTime("--until", until, now); err != nil {
				return err
			}
			if !opts.Since.IsZero() && !opts.Until.IsZero() && !opts.Until.After(opts.Since) {
				return errors.New("--until must be later than --since")
			}

			path := ""
			if len(args) == 1 {
				path = args[0]
			} else {
				path = strings.TrimSpace(os.Getenv(auditLogEnv))
			}
			if path == "" {
				return fmt.Errorf("no audit log named: pass a file, or set %s. "+
					"Record one with 'graphlume serve --audit-log FILE' or "+
					"'graphlume tool call <tool> --audit-log FILE'", auditLogEnv)
			}

			if purge {
				if path == "-" {
					return fmt.Errorf("%w: --purge-args rewrites a file; name one", errInvalidArgument)
				}
				salt, err := loadAuditSalt()
				if err != nil {
					return fmt.Errorf("read audit salt: %w", err)
				}
				rep, err := purgeAuditFile(path, salt)
				if err != nil {
					return err
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), rep)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(),
					"Rewrote %s: removed the arguments from %s event(s); replaced undeclared tool or argument names in %s event(s); %s line(s) that were not readable events were dropped.\n",
					path, humanCount(rep.Purged), humanCount(rep.Scrubbed), humanCount(rep.Dropped))
				return nil
			}

			var in io.Reader
			if path == "-" {
				in, path = cmd.InOrStdin(), "standard input"
			} else {
				f, err := os.Open(path) //nolint:gosec // G304: a path the user typed on their own command line
				if err != nil {
					return fmt.Errorf("open audit log: %w", err)
				}
				defer func() { _ = f.Close() }()
				in = f
			}

			sum, err := devmcp.SummarizeAudit(in, opts)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if card {
				return runStatsCard(cmd, g, path, days, opts, sum, svgOut)
			}
			if format == "csv" {
				return renderAuditCSV(out, sum)
			}
			if g.JSON || format == "json" {
				return emitJSON(out, struct {
					File string `json:"file"`
					devmcp.AuditSummary
				}{File: path, AuditSummary: sum})
			}
			renderAuditSummary(out, path, sum)
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "count only calls at or after this date or RFC 3339 time")
	cmd.Flags().StringVar(&until, "until", "", "count only calls before this date or RFC 3339 time")
	cmd.Flags().IntVar(&slowest, "slowest", devmcp.DefaultSlowestCalls,
		fmt.Sprintf("how many of the slowest calls to list (at most %d)", devmcp.MaxSlowestCalls))
	cmd.Flags().StringVar(&session, "session", "", "filter events to a single session ID")
	cmd.Flags().StringVar(&export, "export", "", "export format: csv or json (argument-free)")
	cmd.Flags().BoolVar(&purge, "purge-args", false,
		"rewrite the log without arguments and without undeclared tool and argument names (replaces FILE)")
	cmd.Flags().BoolVar(&card, "card", false,
		"print a screenshot-sized usage card, with the network requests GraphLume itself sent")
	cmd.Flags().IntVar(&days, "days", 0, "with --card, count only the last N days of calls and requests")
	cmd.Flags().StringVar(&svgOut, "svg", "", "with --card, also write the card as a self-contained SVG to this file (- for stdout)")
	return cmd
}

// checkCardFlags refuses the card's flags without --card, and the flags the
// card cannot honour with it.
func checkCardFlags(card bool, days int, svgOut, since, export string, purge bool) error {
	if !card {
		switch {
		case days != 0:
			return fmt.Errorf("%w: --days applies to --card", errInvalidArgument)
		case svgOut != "":
			return fmt.Errorf("%w: --svg applies to --card", errInvalidArgument)
		}
		return nil
	}
	switch {
	case days < 0:
		return fmt.Errorf("%w: --days must not be negative", errInvalidArgument)
	case days > 36600:
		return fmt.Errorf("%w: --days %d: at most 36600", errInvalidArgument, days)
	case days > 0 && strings.TrimSpace(since) != "":
		return fmt.Errorf("%w: --days and --since both set where counting starts; give one", errInvalidArgument)
	case strings.TrimSpace(export) != "":
		return fmt.Errorf("%w: --card and --export are different outputs; give one (--json prints the card as JSON)", errInvalidArgument)
	case purge:
		return fmt.Errorf("%w: --card reads a log and --purge-args rewrites it; give one", errInvalidArgument)
	}
	return nil
}

// runStatsCard adds the network ledger, over the same window, to the summary
// and prints the card: as text, as JSON under --json, and as SVG with --svg.
func runStatsCard(cmd *cobra.Command, g *Global, path string, days int, opts devmcp.AuditSummaryOptions,
	sum devmcp.AuditSummary, svgOut string) error {
	ledger := download.LedgerPath()
	var net download.Requests
	if ledger != "" {
		var err error
		if net, err = download.CountRequests(ledger, opts.Since, opts.Until); err != nil {
			return err
		}
	}
	c := buildStatsCard(cardLogName(path), cardWindow(days, opts.Since, opts.Until), sum, net, ledger != "")
	if svgOut != "" {
		if err := writeOutput(cmd, svgOut, renderStatsCardSVG(c)); err != nil {
			return err
		}
		if svgOut == "-" {
			return nil
		}
	}
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), c)
	}
	renderStatsCard(cmd.OutOrStdout(), c)
	return nil
}

// purgeAuditFile rewrites an audit log in place without legacy arguments. The
// new file is written beside the old one with the same owner-only mode and
// renamed over it, so a failure part-way leaves the original as it was.
//
// Every file operation goes through an os.Root opened on the log's directory,
// so the check that the log is a regular file, the read, the temporary file
// and the rename all act on that one directory: a symbolic link swapped in
// between the check and the rename cannot redirect the rewrite elsewhere.
func purgeAuditFile(path string, salt []byte) (devmcp.AuditPurgeReport, error) {
	var rep devmcp.AuditPurgeReport
	dir, name := filepath.Split(filepath.Clean(path))
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return rep, fmt.Errorf("open audit log: %w", err)
	}
	defer func() { _ = root.Close() }()
	fi, err := root.Lstat(name)
	if err != nil {
		return rep, fmt.Errorf("open audit log: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return rep, fmt.Errorf("%w: %s is not a regular file", errInvalidArgument, path)
	}
	in, err := root.Open(name)
	if err != nil {
		return rep, fmt.Errorf("open audit log: %w", err)
	}
	defer func() { _ = in.Close() }()
	tmpName, tmp, err := createPurgeTemp(root, name)
	if err != nil {
		return rep, fmt.Errorf("rewrite audit log: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = root.Remove(tmpName)
		}
	}()
	rep, err = devmcp.PurgeAuditArguments(in, tmp, salt)
	if err != nil {
		return rep, err
	}
	if err := tmp.Sync(); err != nil {
		return rep, err
	}
	if err := tmp.Close(); err != nil {
		return rep, err
	}
	if err := root.Rename(tmpName, name); err != nil {
		return rep, fmt.Errorf("replace audit log: %w", err)
	}
	ok = true
	return rep, nil
}

// createPurgeTemp creates an owner-only temporary file beside name inside
// root. O_EXCL makes a name collision a retry, never an overwrite.
func createPurgeTemp(root *os.Root, name string) (string, *os.File, error) {
	var lastErr error
	for range 16 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", nil, err
		}
		tmpName := "." + name + ".purge-" + hex.EncodeToString(b[:])
		f, err := root.OpenFile(tmpName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return tmpName, f, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", nil, err
		}
		lastErr = err
	}
	return "", nil, lastErr
}

// renderAuditCSV writes the per-tool table with encoding/csv, so a tool
// name holding a comma or a quote (a log can hold any name a client typed)
// is quoted rather than shifting every column after it, and through
// csvcell.Row, so a name a client chose cannot become a spreadsheet formula.
func renderAuditCSV(out io.Writer, sum devmcp.AuditSummary) error {
	w := csv.NewWriter(out)
	_ = w.Write([]string{"tool", "calls", "failures", "failure_rate", "empty_count", "result_bytes",
		"estimated_tokens", "share_pct", "p50_ms", "p95_ms", "p99_ms"})
	for _, t := range sum.Tools {
		_ = w.Write(csvcell.Row(
			t.Name, strconv.FormatInt(t.Calls, 10), strconv.FormatInt(t.ToolErrors+t.ProtocolErrors, 10),
			strconv.FormatFloat(t.FailureRate, 'f', 4, 64), strconv.FormatInt(t.EmptyCount, 10),
			strconv.FormatInt(t.ResultBytes, 10), strconv.FormatInt(t.EstimatedResultTokens, 10),
			strconv.FormatFloat(t.SharePct, 'f', 2, 64),
			strconv.FormatInt(t.P50MS, 10), strconv.FormatInt(t.P95MS, 10), strconv.FormatInt(t.P99MS, 10),
		))
	}
	w.Flush()
	return w.Error()
}

// parseStatsTime reads a date, an RFC 3339 time, or a duration back from
// now (24h, 90m, 7d). A bare date is midnight UTC, matching the UTC days the
// summary groups by.
func parseStatsTime(flag, value string, now time.Time) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse("2006-01-02", value); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.UTC(), nil
	}
	if d, ok := strings.CutSuffix(value, "d"); ok {
		if n, err := strconv.Atoi(d); err == nil && n > 0 && n <= 36600 {
			return now.Add(-time.Duration(n) * 24 * time.Hour), nil
		}
	} else if d, err := time.ParseDuration(value); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("%s %q: want a date such as 2026-11-01, an RFC 3339 time such as "+
		"2026-11-01T09:00:00Z, or a duration back from now such as 24h or 7d", flag, value)
}

func renderAuditSummary(out io.Writer, path string, sum devmcp.AuditSummary) {
	fmt.Fprintf(out, "Audit log: %s\n", path)
	if sum.Calls == 0 {
		fmt.Fprintln(out, "No tool calls recorded.")
		renderAuditFootnotes(out, sum)
		return
	}

	fmt.Fprintf(out, "%s call(s) from %s to %s, %s failed (%s).\n",
		humanCount(sum.Calls), sum.First, sum.Last, humanCount(sum.Failures), percent(sum.FailureRate))
	fmt.Fprintf(out, "Answers: %s bytes of text, an estimated %s tokens. Time answering: %s ms.\n",
		humanCount(sum.ResultBytes), humanCount(sum.EstimatedResultTokens), humanCount(sum.DurationMS))

	if sum.SessionCount > 0 || sum.LoopCount > 0 || sum.FailureStreakCount > 0 || sum.TokenSpikeCount > 0 {
		fmt.Fprintf(out, "Sessions: %s. Repeated-call loops: %s. Failure streaks (3 failed or empty answers in a row in one session): %s. Answers of 8,000 estimated tokens or more: %s.\n",
			humanCount(sum.SessionCount), humanCount(sum.LoopCount), humanCount(sum.FailureStreakCount), humanCount(sum.TokenSpikeCount))
	}
	if sum.ClientGroups > 0 {
		fmt.Fprintf(out, "Of those sessions, %s are per client, not per conversation: stateless HTTP calls that sent no %s are grouped by client name and version, so their loops and streaks are per client.\n",
			humanCount(sum.ClientGroups), devmcp.SessionHeader)
	}
	for _, r := range sum.Recommendations {
		fmt.Fprintf(out, "Suggestion: %s\n", r)
	}

	renderAuditGroups(out, "BY TOOL", "TOOL", sum.Tools)
	renderAuditGroups(out, "BY TRANSPORT", "TRANSPORT", sum.Transports)
	renderAuditGroups(out, "BY DAY (UTC)", "DAY", sum.Days)

	if len(sum.Slowest) > 0 {
		fmt.Fprintln(out, "\nSLOWEST CALLS")
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		fmt.Fprintln(tw, "TIME (UTC)\tTOOL\tTRANSPORT\tMS\tANSWER BYTES\tOUTCOME")
		for _, c := range sum.Slowest {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
				c.Time, c.Tool, c.Transport, humanCount(c.DurationMS), humanCount(c.ResultBytes), c.Outcome)
		}
		_ = tw.Flush()
	}

	if sum.CitedFiles != nil {
		fmt.Fprintln(out, "\nFILES THE ANSWERS NAMED")
		// One line per transport, because what "once" means differs: a
		// protocol session counts a file once however many answers name it,
		// while every shell call is a session of its own and counts it again.
		// A single total would add figures that are not the same kind.
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		fmt.Fprintln(tw, "TRANSPORT\tFILES\tBYTES WHEN INDEXED\tEST. TOKENS\tA FILE IS COUNTED")
		for _, tr := range sum.Transports {
			if tr.CitedFiles == 0 {
				continue
			}
			counted := "once per session"
			if tr.Name == "cli" {
				counted = "once per call: each 'tool call' is its own session"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", tr.Name, humanCount(tr.CitedFiles),
				humanCount(tr.CitedFileBytes), humanCount(devmcp.EstimateTokens(tr.CitedFileBytes)), counted)
		}
		_ = tw.Flush()
		fmt.Fprintln(out, wrapText("This is the size of the indexed files the answers pointed at: an upper bound on "+
			"what reading those files whole would have cost. It is not a saving. An agent with search "+
			"would not necessarily have read them, and could have read parts.", 88))
	}
	renderAuditFootnotes(out, sum)
}

func renderAuditGroups(out io.Writer, title, column string, rows []devmcp.AuditGroup) {
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s\n", title)
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	fmt.Fprintf(tw, "%s\tCALLS\tFAILED\tFAIL RATE\tANSWER BYTES\tEST. TOKENS\tTOTAL MS\tSLOWEST MS\tP50\tP95\tP99\n", column)
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.Name, humanCount(r.Calls), humanCount(r.ToolErrors+r.ProtocolErrors), percent(r.FailureRate),
			humanCount(r.ResultBytes), humanCount(r.EstimatedResultTokens),
			humanCount(r.DurationMS), humanCount(r.SlowestMS),
			latencyLabel(r.P50MS), latencyLabel(r.P95MS), latencyLabel(r.P99MS))
	}
	_ = tw.Flush()
}

func renderAuditFootnotes(out io.Writer, sum devmcp.AuditSummary) {
	fmt.Fprintln(out)
	if sum.Calls > 0 {
		fmt.Fprintln(out, wrapText("Token figures are estimates: "+sum.TokenEstimate+". Times are the whole "+
			"milliseconds the log records, so a call faster than 1 ms counts as 0. This is usage; no "+
			"saving is reported because none has been measured.", 88))
	}
	if sum.OutsideRange > 0 {
		fmt.Fprintf(out, "%s call(s) fell outside --since/--until and were not counted.\n", humanCount(sum.OutsideRange))
	}
	if sum.FilteredSession > 0 {
		fmt.Fprintf(out, "%s call(s) from other sessions were left out by --session.\n", humanCount(sum.FilteredSession))
	}
	if sum.SkippedLines > 0 {
		fmt.Fprintf(out, "%s line(s) were not audit events and were skipped.\n", humanCount(sum.SkippedLines))
	}
	if sum.LegacyArgumentEvents > 0 {
		fmt.Fprintln(out, wrapText(fmt.Sprintf("NOTE: %s event(s) in this log were written by a GraphLume "+
			"version before 1.0.1, which recorded each call's input as sent. Current versions record only its "+
			"shape and a salted hash. Run 'graphlume stats --purge-args FILE' to remove the old values.",
			humanCount(sum.LegacyArgumentEvents)), 88))
	}
	if sum.UndeclaredNameEvents > 0 {
		fmt.Fprintln(out, wrapText(fmt.Sprintf("NOTE: %s event(s) in this log carry a tool or argument name GraphLume "+
			"does not declare, written by a version before 1.1.0 that kept names a client invented. They are "+
			"counted under (unknown) above and never printed. Run 'graphlume stats --purge-args FILE' to replace "+
			"them in the file.", humanCount(sum.UndeclaredNameEvents)), 88))
	}
}

// latencyLabel is a histogram percentile as an upper bound: "<=250ms", or
// ">60s" for the overflow bucket.
func latencyLabel(ms int64) string {
	switch {
	case ms <= 0:
		return "-"
	case ms >= devmcp.LatencyOverflowMS:
		return ">60s"
	}
	return "<=" + humanCount(ms) + "ms"
}

// percent renders a 0..1 rate with one decimal.
func percent(rate float64) string {
	return fmt.Sprintf("%.1f%%", 100*rate)
}
