package hookrouter

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
)

func shellSearchIndex() *fakeIndex {
	return &fakeIndex{syms: map[string][]hookindex.Symbol{"ChargeCard": {{Name: "ChargeCard", Kind: "function", Path: "billing/charge.go",
		Start: 4, End: 9, TotalCallers: 3, Callers: []hookindex.Caller{{Name: "RefundCard", Path: "billing/refund.go", Line: 7, Confidence: "exact"}}}}}}
}

// A grep or rg run through the shell for one indexed name gets the index's
// answer as added context; the command always runs as written.
func TestShellSearchAddsTheGraphAnswer(t *testing.T) {
	ix := shellSearchIndex()
	for _, c := range []struct {
		name    string
		command string
		added   bool
	}{
		{"grep -rn", "grep -rn ChargeCard .", true},
		{"grep, no path", "grep -r ChargeCard", true},
		{"grep -e", "grep -rn -e ChargeCard .", true},
		{"grep -w", "grep -rnw ChargeCard billing", true},
		{"grep with context", "grep -rn -A3 ChargeCard .", true},
		{"grep with a separate context value", "grep -rn -C 2 ChargeCard .", true},
		{"grep --include", "grep -rn --include=*.go ChargeCard .", true},
		{"rg", "rg ChargeCard", true},
		{"rg quoted", `rg "ChargeCard" billing`, true},
		{"rg with a type", "rg -t go ChargeCard", true},
		{"rg with a glob", "rg -g '*.go' -n ChargeCard", true},
		{"rg --regexp=", "rg --regexp=ChargeCard", true},
		{"rg after --", "rg -n -- ChargeCard .", true},
		{"env assignment", "LC_ALL=C grep -rn ChargeCard .", true},
		{"cd into the project", "cd billing && rg ChargeCard", true},
		{"absolute grep", "/usr/bin/grep -rn ChargeCard .", true},
		{"merged output", "rg ChargeCard 2>&1", true},

		{"a regex", "grep -rn 'Charge.*' .", false},
		{"alternation", `rg "ChargeCard|RefundCard"`, false},
		{"word boundary", `rg '\bChargeCard\b'`, false},
		{"two words", `grep -rn "func ChargeCard" .`, false},
		{"qualified", "rg billing.ChargeCard", false},
		{"short", "rg ab", false},
		{"not indexed", "rg NothingCalledThis", false},
		{"ignoring case", "grep -rni ChargeCard .", false},
		{"ignoring case, long", "rg --ignore-case ChargeCard", false},
		{"inverted", "grep -rv ChargeCard .", false},
		{"two patterns", "grep -e ChargeCard -e RefundCard -r .", false},
		{"patterns from a file", "grep -f pats.txt -r .", false},
		{"rg --files", "rg --files", false},
		{"no pattern", "grep -rn", false},
		{"outside the project", "grep -rn ChargeCard /etc", false},
		{"one path outside", "grep -rn ChargeCard . /etc", false},
		{"up and out", "rg ChargeCard ..", false},
		{"cd out", "cd /etc && rg ChargeCard", false},
		{"cd to a variable", "cd $HOME && rg ChargeCard", false},
		{"a pipe", "grep -rn ChargeCard . | head", false},
		{"a list", "grep -rn ChargeCard . ; ls", false},
		{"substitution", "grep -rn $(echo ChargeCard) .", false},
		{"another program", "ag ChargeCard", false},
		{"git grep", "git grep ChargeCard", false},
		{"egrep", "egrep -rn ChargeCard .", false},
	} {
		r := router(t, ix, Rules{})
		in := bash(c.command)
		in.CWD = r.Root
		out, row, record := r.Dispatch(context.Background(), in)
		if !record {
			t.Errorf("%s: not recorded", c.name)
			continue
		}
		if (out != nil) != c.added {
			t.Errorf("%s: answered=%v, want %v (%+v)", c.name, out != nil, c.added, out)
			continue
		}
		if out == nil {
			continue
		}
		if out.Hook.Decision != "" || out.Hook.Input != nil || out.Hook.Reason != "" {
			t.Errorf("%s: blocked or rewrote the command: %+v", c.name, out.Hook)
		}
		if row.Route != hookledger.RoutePassthrough || row.Raw != 0 || !row.Search {
			t.Errorf("%s: row %+v", c.name, row)
		}
		for _, want := range []string{"billing/charge.go:4", "called at billing/refund.go:7 by RefundCard [exact]", "and 2 more callers",
			"3 callers", "unresolved, not unused", evidence} {
			if !strings.Contains(out.Hook.Context, want) {
				t.Errorf("%s: lacks %q:\n%s", c.name, want, out.Hook.Context)
			}
		}
	}
}

// The answer is context in either hook mode: the shell search is never denied.
func TestShellSearchIsContextInEveryMode(t *testing.T) {
	for _, mode := range []string{ModeDeny, ModeEnrich} {
		r := router(t, shellSearchIndex(), Rules{})
		r.Config.HookMode = mode
		in := bash("rg ChargeCard")
		in.CWD = r.Root
		out, _, _ := r.Dispatch(context.Background(), in)
		if out == nil || out.Hook.Decision != "" || out.Hook.Context == "" {
			t.Errorf("%s: %+v", mode, out)
		}
	}
}

func TestShellSearchRespectsTheGuardAndTheIndex(t *testing.T) {
	r := router(t, shellSearchIndex(), Rules{})
	r.Config.GrepGuard = false
	in := bash("rg ChargeCard")
	in.CWD = r.Root
	if out, _, _ := r.Dispatch(context.Background(), in); out != nil {
		t.Error("answered with the guard off")
	}
	for _, r := range []*Router{
		{Root: t.TempDir(), Config: DefaultConfig()},
		{Root: t.TempDir(), Config: DefaultConfig(), Index: func(context.Context) Index { return nil }},
		router(t, &fakeIndex{err: context.DeadlineExceeded, syms: shellSearchIndex().syms}, Rules{}),
	} {
		in := bash("rg ChargeCard")
		in.CWD = r.Root
		if out, _, _ := r.Dispatch(context.Background(), in); out != nil {
			t.Errorf("answered without an index: %+v", out)
		}
	}
}

// A working directory outside the project is a search of something else.
func TestShellSearchFromOutsideTheProject(t *testing.T) {
	r := router(t, shellSearchIndex(), Rules{})
	in := bash("rg ChargeCard")
	in.CWD = filepath.Dir(r.Root)
	if out, _, _ := r.Dispatch(context.Background(), in); out != nil {
		t.Errorf("answered for a search outside the project: %+v", out)
	}
}

// A cancelled decision adds nothing.
func TestShellSearchPastItsDeadline(t *testing.T) {
	r := router(t, shellSearchIndex(), Rules{})
	r.Index = func(ctx context.Context) Index {
		if ctx.Err() != nil {
			return nil
		}
		return shellSearchIndex()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	in := bash("rg ChargeCard")
	in.CWD = r.Root
	if out, _, _ := r.Dispatch(ctx, in); out != nil {
		t.Errorf("answered past the deadline: %+v", out)
	}
}

// explainedLedger is a session that was already given an answer to a search.
type explainedLedger struct {
	fakeLedger
	session string
}

func (l *explainedLedger) SearchExplained(_ context.Context, session string) bool {
	return session == l.session
}

// What the index's answer to a search is, and what its callers cannot say, is
// told a session whole once. The short form still says how far to trust it,
// and an agent that was not told, or is not known, is told whole.
func TestSearchAnswerIsExplainedOnce(t *testing.T) {
	for _, tool := range []string{"Bash", "Grep"} {
		ask := func(session string, unknown bool) string {
			t.Helper()
			r := router(t, shellSearchIndex(), Rules{})
			r.Ledger = func(context.Context) SessionLedger { return &explainedLedger{session: "told"} }
			in := Input{ToolName: "Grep", ToolInput: map[string]any{"pattern": "ChargeCard"}}
			if tool == "Bash" {
				in = bash("rg ChargeCard")
			}
			in.CWD, in.SessionID, in.AgentUnknown = r.Root, session, unknown
			out, _, _ := r.Dispatch(context.Background(), in)
			if out == nil {
				t.Fatalf("%s: not answered", tool)
			}
			for _, want := range []string{"ChargeCard is an indexed definition", "unresolved, not unused", evidence, "billing/charge.go:4"} {
				if !strings.Contains(out.Hook.Context, want) {
					t.Errorf("%s: lacks %q:\n%s", tool, want, out.Hook.Context)
				}
			}
			return out.Hook.Context
		}
		whole := ask("new", false)
		if !strings.Contains(whole, callersCaveat) {
			t.Errorf("%s: the first answer is not explained:\n%s", tool, whole)
		}
		if again := ask("told", false); strings.Contains(again, callersCaveat) || len(again) > len(whole)-200 {
			t.Errorf("%s: %d bytes after %d, want the explanation left out:\n%s", tool, len(again), len(whole), again)
		}
		for name, got := range map[string]string{"no session": ask("", false), "agent not known": ask("told", true)} {
			if got != whole {
				t.Errorf("%s, %s: not explained:\n%s", tool, name, got)
			}
		}
	}
}
