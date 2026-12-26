package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/discover"
	"github.com/sutrakam/graphlume/internal/hookledger"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
)

func newGainCmd(g *Global) *cobra.Command {
	var days int
	cmd := &cobra.Command{
		Use:   "gain",
		Short: "Show what the Claude Code hook kept out of the context, from the local ledger",
		Long: `Adds up .graphlume/hooks.db: the output of wrapped commands before and after,
what the Read guard answered in place of a file, and what the Grep guard
added to a search.

The wrapped commands are measured. The Read guard's figure is what the Read
would have returned (at most a file's first 2,000 lines, and nothing of a file
Claude Code refuses for its size) less the lines read and the outline. It is
net of what the session read of the same file afterwards, up to what was kept
out of that file, when the PostToolUse recorder is registered
('init --claude'), and an upper bound otherwise. The Grep guard adds its
answer to a search that runs, so it keeps nothing out and its line is what it
added. Shell output is counted less the lines the same agent already had. A row from a build that denied the search is an estimate of what the
search would have printed, and nothing when the search followed. Each line
says which. What holds savings back, such as a missing index, is listed below
them. Tokens are bytes / 4. What sandbox_query read back of a kept output
comes off the total. The definitions read_symbol returned are set beside the files
they are in, and GraphLume's MCP answers, when an audit log records them, are
listed; neither is added: what an agent would otherwise have read is not known. The prompt cache is not here either: its figures are Claude Code's, and
'graphlume statusline' shows them without storing them.

The Savings page of 'graphlume ui' shows the same figures as they change.

  graphlume gain
  graphlume gain --days 30 --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if days < 1 || days > hookledger.KeepDays {
				return fmt.Errorf("%w: --days %d: want 1 to %d (rows are kept %d days)", errInvalidArgument, days, hookledger.KeepDays, hookledger.KeepDays)
			}
			root := g.Config().RepoRoot
			since := time.Now().AddDate(0, 0, -days)
			rep, err := savingsOf(cmd.Context(), root, days, time.Now(), func() *discover.MCP { return mcpUsage(root, since) })
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			return renderGain(cmd.OutOrStdout(), root, rep)
		},
	}
	cmd.Flags().IntVar(&days, "days", 7, "how many days back to count")
	return cmd
}

// ledgerReads is what the PostToolUse recorder kept since t; none without it.
func ledgerReads(ctx context.Context, root string, t time.Time) []hookledger.ReadRow {
	l, err := hookledger.OpenReadOnly(ctx, root)
	if err != nil {
		return nil
	}
	defer func() { _ = l.Close() }()
	reads, _ := l.ReadsSince(ctx, t)
	return reads
}

// ledgerEvents is what the MCP server recorded since t; none without a ledger.
func ledgerEvents(ctx context.Context, root string, t time.Time) []hookledger.Event {
	l, err := hookledger.OpenReadOnly(ctx, root)
	if err != nil {
		return nil
	}
	defer func() { _ = l.Close() }()
	events, _ := l.EventsSince(ctx, t)
	return events
}

// recordSpared puts one MCP answer's size in the ledger.
func recordSpared(ctx context.Context, root string, a devmcp.SparedAnswer) error {
	e := hookledger.Event{Time: time.Now(), Source: hookledger.SourceReadSymbol, Shown: a.Shown}
	switch {
	case a.Kept && !a.OfAnswer:
		e.Source = hookledger.SourceSandboxQuery
	case !a.Kept:
		e.PathKey, e.Raw = hookledger.PathKey(a.Path), hookledger.ReadReturn(a.FileBytes, a.FileLines)
	}
	return hookledger.RecordEvent(ctx, root, e)
}

// sparedWriter records savings beside the answers, not before them: the ledger
// may be held by another process for seconds. Events are written one at a
// time, and one more than maxSparedWaiting is dropped.
type sparedWriter struct {
	root    string
	mu      sync.Mutex
	wg      sync.WaitGroup
	waiting atomic.Int32
}

const maxSparedWaiting = 256

func (w *sparedWriter) add(ctx context.Context, a devmcp.SparedAnswer) {
	if w.waiting.Add(1) > maxSparedWaiting {
		w.waiting.Add(-1)
		return
	}
	ctx = context.WithoutCancel(ctx)
	w.wg.Go(func() {
		defer w.waiting.Add(-1)
		w.mu.Lock()
		defer w.mu.Unlock()
		_ = recordSpared(ctx, w.root, a)
	})
}

// wait returns when every event is written, or after a few seconds: a server
// that is stopping does not wait for a ledger that stays locked.
func (w *sparedWriter) wait() {
	done := make(chan struct{})
	go func() { w.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
	}
}

// ledgerRows is the project's ledger since t; a project without one has none.
func ledgerRows(ctx context.Context, root string, t time.Time) ([]hookledger.Row, error) {
	l, err := hookledger.OpenReadOnly(ctx, root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = l.Close() }()
	return l.Since(ctx, t)
}

// mcpUsage reads the audit log `init --agents` has the server write. It is nil
// when there is none.
func mcpUsage(root string, since time.Time) *discover.MCP {
	f, err := os.Open(filepath.Join(root, IndexDir, "audit.jsonl")) //nolint:gosec // G304: a fixed name under the project
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	sum, err := devmcp.SummarizeAudit(f, devmcp.AuditSummaryOptions{Since: since.UTC()})
	if err != nil || sum.Calls == 0 {
		return nil
	}
	m := &discover.MCP{Calls: sum.Calls, ResultBytes: sum.ResultBytes}
	if sum.CitedFiles != nil {
		m.NamedBytes = sum.CitedFiles.Bytes
	}
	for _, t := range sum.Tools {
		if t.Name == "skeleton" {
			m.Skeletons = t.Calls
		}
	}
	return m
}

func renderGain(out io.Writer, root string, s savingsReport) error {
	_, _ = fmt.Fprintf(out, "GraphLume gain: %s, last %d days\n\n", root, s.Days)
	if s.Wrap.Events+s.Read.Events+s.Grep.Events+s.Grep.SearchedAnyway+s.Repeats.Events == 0 {
		_, _ = fmt.Fprintf(out, "Nothing saved yet: %s tool calls seen, all passed through.\n", humanCount(s.Decisions))
	} else {
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "SOURCE\tEVENTS\tBEFORE\tAFTER\tTOKENS SAVED\tBASIS")
		for _, r := range []struct {
			name string
			l    discover.Line
		}{{"wrapped commands", s.Wrap}, {"Read guard", s.Read}, {"Grep guard", s.Grep}, {"repeated output left out", s.Repeats}, {"kept output read back", s.ReadBack}} {
			if (r.l == s.ReadBack || r.l == s.Repeats) && r.l.Events == 0 {
				continue
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.name, humanCount(r.l.Events), humanBytes(r.l.Raw), humanBytes(r.l.Compressed), humanCount(r.l.Saved), r.l.Basis)
		}
		_, _ = fmt.Fprintf(tw, "total\t\t%s\t%s\t%s\n", humanBytes(s.TotalRaw), humanBytes(s.TotalShown), humanCount(s.TotalSaved))
		if err := tw.Flush(); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(out, "\n%s of %s tool calls seen passed through; %s wrapped commands failed, %s raw logs saved.\n",
			humanCount(s.Passed), humanCount(s.Decisions), humanCount(s.Failed), humanCount(s.Logs))
		if s.Grep.SearchedAnyway > 0 {
			_, _ = fmt.Fprintf(out, "%s Grep guard answers were followed by the same search as text: they are counted as shown, with nothing saved.\n",
				humanCount(s.Grep.SearchedAnyway))
		}
	}
	if s.Symbols.Events > 0 {
		_, _ = fmt.Fprintf(out, "read_symbol (not added): %s answers of %s in all; the files they are in are %s, the most that could have been read instead.\n",
			humanCount(s.Symbols.Events), humanBytes(s.Symbols.Compressed), humanBytes(s.Symbols.Raw))
	}
	if s.MCP != nil {
		_, _ = fmt.Fprintf(out, "MCP (not added): %s calls, %s of them skeletons, answered %s; the indexed files they named are %s in all, the most that could have been read instead.\n",
			humanCount(s.MCP.Calls), humanCount(s.MCP.Skeletons), humanBytes(s.MCP.ResultBytes), humanBytes(s.MCP.NamedBytes))
	}
	for _, gap := range s.Gaps {
		_, _ = fmt.Fprintf(out, "Held back: %s. %s\n", gap.What, gap.Do)
	}
	_, err := fmt.Fprintf(out, "Tokens are %s.\n", s.Estimate)
	return err
}
