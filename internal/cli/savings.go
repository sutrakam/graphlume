package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/discover"
	"github.com/sutrakam/graphlume/internal/hookledger"
)

// savingsReport is what `gain` prints and the Savings page shows.
type savingsReport struct {
	discover.Gain
	// Today is the local calendar day's part of the total.
	Today int64 `json:"today_tokens_saved"`
	// Recent is the last calls something was saved or spent on, newest first.
	Recent []savedCall `json:"recent"`
	// Gaps is what holds savings back in this project.
	Gaps  []savingsGap `json:"gaps"`
	AsOf  string       `json:"as_of"`
	Hook  bool         `json:"hook_registered"`
	Index bool         `json:"indexed"`
}

// savedCall is one call, by what answered it. Never a command or a path: the
// ledger has neither.
type savedCall struct {
	Time  string `json:"time"`
	What  string `json:"what"`
	Raw   int64  `json:"raw_bytes"`
	Shown int64  `json:"shown_bytes"`
	Saved int64  `json:"tokens_saved"`
}

// savingsGap is one reason less is saved than could be, and what to do.
type savingsGap struct {
	Code string `json:"code"`
	What string `json:"what"`
	Do   string `json:"do"`
}

const (
	// savedCallsKept is how many calls Recent holds.
	savedCallsKept = 12
	// mostlyPassed is the share of calls let through, of at least
	// mostlyPassedOf, that is worth a word.
	mostlyPassed   = 0.95
	mostlyPassedOf = 50
)

// savingsOf reads the project's ledger. mcp is the audit log's part, asked for
// apart because that file can be large.
func savingsOf(ctx context.Context, root string, days int, now time.Time, mcp func() *discover.MCP) (savingsReport, error) {
	since := now.AddDate(0, 0, -days)
	rows, err := ledgerRows(ctx, root, since)
	if err != nil {
		return savingsReport{}, err
	}
	events := ledgerEvents(ctx, root, since)
	rep := savingsReport{Gain: discover.SumNet(rows, ledgerReads(ctx, root, since), days, since),
		AsOf: now.UTC().Format(time.RFC3339), Recent: recentSaved(rows, events)}
	rep.ByDay = withReadBackDays(rep.ByDay, events)
	rep.AddEvents(events)
	rep.MCP = mcp()
	today := now.Local().Format("2006-01-02")
	for _, d := range rep.ByDay {
		if d.Date == today {
			rep.Today = d.Saved
		}
	}
	rep.setGaps(root)
	return rep, nil
}

// withReadBackDays adds the days that hold a read of kept output and no call, so
// that what the read cost counts on its day as it does in the total.
func withReadBackDays(days []discover.Day, events []hookledger.Event) []discover.Day {
	for _, e := range events {
		date := e.Time.Local().Format("2006-01-02")
		if e.Source == hookledger.SourceSandboxQuery && !slices.ContainsFunc(days, func(d discover.Day) bool { return d.Date == date }) {
			days = append(days, discover.Day{Date: date})
		}
	}
	return days
}

// recentSaved is the newest calls that saved or spent something.
func recentSaved(rows []hookledger.Row, events []hookledger.Event) []savedCall {
	type at struct {
		when time.Time
		call savedCall
	}
	var all []at
	add := func(when time.Time, what string, raw, shown int64) {
		all = append(all, at{when, savedCall{Time: when.UTC().Format(time.RFC3339), What: what, Raw: raw, Shown: shown, Saved: (raw - shown) / 4}})
	}
	for _, r := range rows {
		switch {
		case r.ExitCode != nil:
			add(r.Time, "shortened a command's output", r.Raw, r.Compressed)
		case r.Route == hookledger.RouteRead:
			add(r.Time, "answered a Read with less than the file", min(max(r.Raw, 0), hookledger.ReadMaxBytes), r.Compressed)
		case r.Route == hookledger.RouteGrep:
			add(r.Time, "added the index's answer to a search", r.Raw, r.Compressed)
		}
	}
	for _, e := range events {
		switch {
		case e.Source == hookledger.SourceSandboxQuery:
			add(e.Time, "read kept output back", 0, e.Shown)
		case e.Source == hookledger.SourceRepeat && e.Raw > 0:
			add(e.Time, "left out output the agent already had", e.Raw, e.Shown)
		case e.Source == hookledger.SourceRepeat:
			add(e.Time, "showed output again when asked", 0, e.Shown)
		}
	}
	slices.SortStableFunc(all, func(a, b at) int { return b.when.Compare(a.when) })
	out := make([]savedCall, 0, savedCallsKept)
	for _, a := range all[:min(len(all), savedCallsKept)] {
		out = append(out, a.call)
	}
	return out
}

// setGaps says what holds savings back, the cause of most first.
func (r *savingsReport) setGaps(root string) {
	r.Gaps = []savingsGap{}
	gap := func(code, what, do string) { r.Gaps = append(r.Gaps, savingsGap{Code: code, What: what, Do: do}) }
	home, _ := os.UserHomeDir()
	r.Hook = hookRegistered(home, root)
	_, err := os.Stat(projectIndexPath(root))
	r.Index = err == nil
	switch {
	case !r.Hook:
		gap("no_hook", "the Claude Code hook is not registered in this project, so nothing is shortened or counted",
			"Run 'graphlume init --claude', then restart Claude Code.")
	case r.Decisions == 0:
		gap("no_calls", "the hook is registered and has seen no call", "Restart Claude Code in this project if it has not been since.")
	}
	if !r.Index {
		gap("no_index", "the project has no index, so no Read or search can be answered from it", "Run 'graphlume index'.")
	}
	if !r.Hook {
		return
	}
	post, bash, others := hookNeighbours(home, root)
	switch {
	case !post:
		gap("no_recorder", "the hook that records what Reads return is not registered, so a repeated Read is not noticed and the Read figure is an upper bound",
			"Run 'graphlume init --claude' again.")
	case !bash:
		gap("no_repeats", "the recorder is registered without shell commands, so output the agent already has is sent again",
			"Run 'graphlume init --claude' again, then restart Claude Code.")
	}
	if len(others) > 0 {
		gap("other_hook", "another hook also handles shell commands ("+strings.Join(others, ", ")+"); when two rewrite one command, which rewrite is used is not defined",
			"Keep one of them: see 'graphlume doctor'.")
	}
	if r.Decisions >= mostlyPassedOf && float64(r.Passed) >= mostlyPassed*float64(r.Decisions) {
		gap("mostly_passed", humanCount(r.Passed)+" of "+humanCount(r.Decisions)+" calls went through unchanged; the hook shortens single commands it knows, not chains, pipes or scripts",
			"Run 'graphlume discover' to see where the text came from.")
	}
}

// interpreters run a hook that is a script of the user's own. Such a hook is
// mostly a check; whether it rewrites a command is not known, and doctor
// lists it.
var interpreters = map[string]bool{"sh": true, "bash": true, "zsh": true, "node": true, "python": true, "python3": true, "bun": true, "deno": true, "npx": true, "a command": true}

// hookNeighbours reports whether the PostToolUse recorder is registered, and
// for Bash too, and names the other programs that handle Bash calls.
func hookNeighbours(home, root string) (post, bash bool, others []string) {
	for _, path := range claudeSettings(home, root) {
		data, err := claudeconfig.ReadFile(path)
		if err != nil {
			continue
		}
		if hooks, err := claudeconfig.PostToolHooks(data); err == nil {
			for _, h := range hooks {
				post = post || h.OursPost()
				bash = bash || h.OursPost() && h.Covers("Bash")
			}
		}
		hooks, _ := claudeconfig.PreToolHooks(data)
		for _, h := range hooks {
			name := hookProgram(h.Command)
			if h.OursCaller() || h.Ours() || !h.Covers("Bash") || interpreters[name] || slices.Contains(others, name) {
				continue
			}
			others = append(others, name)
		}
	}
	slices.Sort(others)
	return post, bash, others
}

// savingsSource answers the Savings page, which asks every few seconds. The
// ledger is read each time; the audit log, which can be long, only when it
// has changed and not more than once in auditEvery.
type savingsSource struct {
	root string
	mu   sync.Mutex
	mcp  map[int]auditPart // by days
}

type auditPart struct {
	size int64
	mod  time.Time
	read time.Time
	sum  *discover.MCP
}

const auditEvery = 30 * time.Second

func newSavingsSource(root string) *savingsSource {
	return &savingsSource{root: root, mcp: map[int]auditPart{}}
}

func (s *savingsSource) report(ctx context.Context, days int) (any, error) {
	now := time.Now()
	return savingsOf(ctx, s.root, days, now, func() *discover.MCP { return s.audit(days, now) })
}

func (s *savingsSource) audit(days int, now time.Time) *discover.MCP {
	fi, err := os.Stat(filepath.Join(s.root, IndexDir, "audit.jsonl"))
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.mcp[days]
	if ok && (now.Sub(p.read) < auditEvery || p.size == fi.Size() && p.mod.Equal(fi.ModTime()) && now.Sub(p.read) < time.Hour) {
		return p.sum
	}
	p = auditPart{size: fi.Size(), mod: fi.ModTime(), read: now, sum: mcpUsage(s.root, now.AddDate(0, 0, -days))}
	s.mcp[days] = p
	return p.sum
}
