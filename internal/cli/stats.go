package cli

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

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

Only numbers, tool names and transports are printed. The log itself records no
call arguments, only their shape (names, types, sizes) and a salted hash. Logs
written before 1.0.1 kept the arguments as sent; stats says when a log holds
such events, and --purge-args rewrites the file without them:

  graphlume stats --purge-args .graphlume/audit.jsonl

Stop any server writing to the log first: the file is replaced, and lines a
server appends to the old file meanwhile are not carried over. Days are UTC. --since and --until take a date (2026-11-01) or an RFC 3339 time;
--since is inclusive and --until exclusive.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts := devmcp.AuditSummaryOptions{Slowest: slowest, Session: strings.TrimSpace(session)}
			if slowest < 0 {
				return errors.New("--slowest must not be negative")
			}
			var err error
			if opts.Since, err = parseStatsTime("--since", since); err != nil {
				return err
			}
			if opts.Until, err = parseStatsTime("--until", until); err != nil {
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
				rep, err := purgeAuditFile(path)
				if err != nil {
					return err
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), rep)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(),
					"Rewrote %s: removed the arguments from %s event(s); %s line(s) that were not readable events were dropped.\n",
					path, humanCount(rep.Purged), humanCount(rep.Dropped))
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
			if strings.EqualFold(strings.TrimSpace(export), "csv") {
				renderAuditCSV(out, sum)
				return nil
			}
			if g.JSON || strings.EqualFold(strings.TrimSpace(export), "json") {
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
		"rewrite the log without the call arguments that versions before 1.0.1 recorded")
	return cmd
}

// purgeAuditFile rewrites an audit log in place without legacy arguments. The
// new file is written beside the old one with the same owner-only mode and
// renamed over it, so a failure part-way leaves the original as it was.
//
// Every file operation goes through an os.Root opened on the log's directory,
// so the check that the log is a regular file, the read, the temporary file
// and the rename all act on that one directory: a symbolic link swapped in
// between the check and the rename cannot redirect the rewrite elsewhere.
func purgeAuditFile(path string) (devmcp.AuditPurgeReport, error) {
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
	rep, err = devmcp.PurgeAuditArguments(in, tmp)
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

func renderAuditCSV(out io.Writer, sum devmcp.AuditSummary) {
	_, _ = fmt.Fprintln(out, "tool,calls,failures,failure_rate,empty_count,result_bytes,estimated_tokens,share_pct,p50_ms,p95_ms,p99_ms")
	for _, t := range sum.Tools {
		_, _ = fmt.Fprintf(out, "%s,%d,%d,%.4f,%d,%d,%d,%.2f,%d,%d,%d\n",
			t.Name, t.Calls, t.ToolErrors+t.ProtocolErrors, t.FailureRate,
			t.EmptyCount, t.ResultBytes, t.EstimatedResultTokens, t.SharePct,
			t.P50MS, t.P95MS, t.P99MS)
	}
}

// parseStatsTime reads a date or an RFC 3339 time. A bare date is midnight UTC,
// matching the UTC days the summary groups by.
func parseStatsTime(flag, value string) (time.Time, error) {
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
	return time.Time{}, fmt.Errorf("%s %q: want a date such as 2026-11-01 or an RFC 3339 time such as 2026-11-01T09:00:00Z", flag, value)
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
	fmt.Fprintf(tw, "%s\tCALLS\tFAILED\tFAIL RATE\tANSWER BYTES\tEST. TOKENS\tTOTAL MS\tSLOWEST MS\n", column)
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.Name, humanCount(r.Calls), humanCount(r.ToolErrors+r.ProtocolErrors), percent(r.FailureRate),
			humanCount(r.ResultBytes), humanCount(r.EstimatedResultTokens),
			humanCount(r.DurationMS), humanCount(r.SlowestMS))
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
	if sum.SkippedLines > 0 {
		fmt.Fprintf(out, "%s line(s) were not audit events and were skipped.\n", humanCount(sum.SkippedLines))
	}
	if sum.LegacyArgumentEvents > 0 {
		fmt.Fprintln(out, wrapText(fmt.Sprintf("NOTE: %s event(s) in this log were written by a GraphLume "+
			"version before 1.0.1, which recorded each call's input as sent. Current versions record only its "+
			"shape and a salted hash. Run 'graphlume stats --purge-args FILE' to remove the old values.",
			humanCount(sum.LegacyArgumentEvents)), 88))
	}
}

// percent renders a 0..1 rate with one decimal.
func percent(rate float64) string {
	return fmt.Sprintf("%.1f%%", 100*rate)
}
