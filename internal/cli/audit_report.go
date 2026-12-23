package cli

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/csvcell"
)

// auditReportRow is one line of `audit report`: what one token did in one
// repository with one tool. Names only; the log holds no arguments.
type auditReportRow struct {
	Token  string `json:"token"`
	Repo   string `json:"repo"`
	Tool   string `json:"tool"`
	Calls  int64  `json:"calls"`
	Errors int64  `json:"errors"`
}

const (
	auditReportNoToken = "(no token)"
	auditReportNoRepo  = "(unknown)"
)

func newAuditReportCmd() *cobra.Command {
	var since, format string
	cmd := &cobra.Command{
		Use:   "report [audit-log]",
		Short: "Per token: the repositories and tools used, with call and error counts",
		Long: `Reads an audit log and prints, for each token name, repository and tool, how
many calls were made and how many failed (a tool error or a protocol error).
Calls made without a token are listed as "(no token)"; lines written before the
log recorded a repository show "(unknown)".

--since takes a date (2026-11-01), an RFC 3339 time or a duration back from now
(30d, 24h); the default is 30d. --format is csv or json (default csv).

With no file it reads the one named by $` + auditLogEnv + `.`,
		Example: `graphlume audit report --since 30d .graphlume/audit.jsonl
graphlume audit report --format json audit.jsonl`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format = strings.ToLower(strings.TrimSpace(format))
			// The global --json asks for the json format; with an explicit
			// --format csv it is a contradiction, not a preference.
			if jsonFlag(cmd) {
				if cmd.Flags().Changed("format") && format != "json" {
					return exitUsage(fmt.Errorf("%w: --json cannot be combined with --format %s", errInvalidArgument, format))
				}
				format = "json"
			}
			if format != "csv" && format != "json" {
				return fmt.Errorf("%w: --format %q: want csv or json", errInvalidArgument, format)
			}
			from, err := parseStatsTime("--since", since, time.Now().UTC())
			if err != nil {
				return err
			}
			path := strings.TrimSpace(os.Getenv(auditLogEnv))
			if len(args) == 1 {
				path = args[0]
			}
			if path == "" {
				return fmt.Errorf("no audit log named: pass a file, or set %s", auditLogEnv)
			}
			f, err := os.Open(path) //nolint:gosec // G304: the operator names their own log
			if err != nil {
				return fmt.Errorf("open audit log: %w", err)
			}
			defer func() { _ = f.Close() }()
			rows, err := buildAuditReport(f, from)
			if err != nil {
				return err
			}
			if format == "json" {
				return emitJSON(cmd.OutOrStdout(), rows)
			}
			return writeAuditReportCSV(cmd.OutOrStdout(), rows)
		},
	}
	cmd.Flags().StringVar(&since, "since", "30d", "count calls from this date, RFC 3339 time or duration back from now")
	cmd.Flags().StringVar(&format, "format", "csv", "output format: csv or json")
	return cmd
}

// maxAuditReportLineBytes bounds one log line, as stats does: a longer line is
// not an audit event and is skipped without being held in memory.
const maxAuditReportLineBytes = 1 << 20

// readReportLine reads one line while holding at most maxAuditReportLineBytes
// of it. tooLong reports a line over the bound, which has been discarded. The
// error is io.EOF once nothing is left.
func readReportLine(br *bufio.Reader) (line []byte, tooLong bool, err error) {
	read := false
	for {
		chunk, isPrefix, rerr := br.ReadLine()
		if rerr != nil {
			if errors.Is(rerr, io.EOF) && read {
				return line, tooLong, nil
			}
			return nil, false, rerr
		}
		read = true
		if !tooLong {
			if len(line)+len(chunk) > maxAuditReportLineBytes {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if !isPrefix {
			return line, tooLong, nil
		}
	}
}

// buildAuditReport groups the log's calls at or after from. Unreadable lines
// and lines with no valid time are skipped, as stats does.
func buildAuditReport(r io.Reader, from time.Time) ([]auditReportRow, error) {
	type key struct{ token, repo, tool string }
	groups := map[key]*auditReportRow{}
	br := bufio.NewReader(r)
	for {
		line, tooLong, err := readReportLine(br)
		if len(line) > 0 && !tooLong {
			var ev struct {
				Time      string `json:"time"`
				TokenName string `json:"token_name"`
				Repo      string `json:"repo"`
				Tool      string `json:"tool"`
				Outcome   string `json:"outcome"`
			}
			if json.Unmarshal(line, &ev) == nil {
				t, terr := time.Parse(time.RFC3339, ev.Time)
				if terr == nil && (from.IsZero() || !t.Before(from)) {
					k := key{ev.TokenName, ev.Repo, ev.Tool}
					if k.token == "" {
						k.token = auditReportNoToken
					}
					if k.repo == "" {
						k.repo = auditReportNoRepo
					}
					g := groups[k]
					if g == nil {
						g = &auditReportRow{Token: k.token, Repo: k.repo, Tool: k.tool}
						groups[k] = g
					}
					g.Calls++
					if ev.Outcome != "" && ev.Outcome != "ok" {
						g.Errors++
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("read audit log: %w", err)
		}
	}
	rows := make([]auditReportRow, 0, len(groups))
	for _, g := range groups {
		rows = append(rows, *g)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Token != b.Token {
			return a.Token < b.Token
		}
		if a.Repo != b.Repo {
			return a.Repo < b.Repo
		}
		return a.Tool < b.Tool
	})
	return rows, nil
}

func writeAuditReportCSV(w io.Writer, rows []auditReportRow) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"token", "repo", "tool", "calls", "errors"}); err != nil {
		return err
	}
	for _, r := range rows {
		if err := cw.Write(csvcell.Row(r.Token, r.Repo, r.Tool, strconv.FormatInt(r.Calls, 10), strconv.FormatInt(r.Errors, 10))); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
