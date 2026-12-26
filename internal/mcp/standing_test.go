package mcp

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

var standingLine = regexp.MustCompile(`(?m)^(provenance: |next_step: |changed since index: |note: these notes from earlier answers|~\d+ tokens ).*\n`)

// withoutStanding is an answer without the lines a conversation is sent once
// (standing.go), so that two answers to one question can be compared.
func withoutStanding(text string) string {
	text = standingLine.ReplaceAllString(text, "")
	var kept []string
	for _, l := range strings.Split(text, "\n") {
		// A batch puts its item's number and action before each note.
		n := strings.TrimPrefix(l, "note: ")
		if _, rest, ok := strings.Cut(n, ": "); ok && strings.HasPrefix(n, "[") {
			n = rest
		}
		if n != l && isStandingNote(n) || isStaleSignal(strings.TrimPrefix(l, "verdict_signal: ")) {
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "\n")
}

// staleServer answers over an index two files have moved past.
func staleServer(t *testing.T, changed *[]string, opts ...fullOption) fullServer {
	t.Helper()
	disk := diskFunc(func() DiskState { return DiskState{Compared: true, Changed: *changed} })
	return newFullServer(t, seedChain, append([]fullOption{func(d *Deps) { d.Disk = disk }}, opts...)...)
}

type diskFunc func() DiskState

func (f diskFunc) DiskState(context.Context, bool) DiskState { return f() }

// The caveat, the changed files and the advice are sent once; the second
// answer still says it is stale, and still gives its verdict.
func TestStandingTextIsSentOnce(t *testing.T) {
	parallelTest(t)
	changed := []string{"other/a.go", "other/b.go"}
	fs := staleServer(t, &changed)
	ask := func(name string) string {
		return resultText(callTool(t, fs.sess, "callers", map[string]any{"name": name}))
	}
	long := []string{"changed since index: 2 files: other/a.go, other/b.go\n", "provenance: What this answer shows of the files above", "verdict_signal: " + staleDiskSignal}
	first := ask("leaf")
	for _, want := range long {
		if !strings.Contains(first, want) {
			t.Errorf("the first answer lacks %q:\n%s", want, first)
		}
	}
	second := ask("middle")
	for _, no := range long {
		if strings.Contains(second, no) {
			t.Errorf("the second answer repeats %q:\n%s", no, second)
		}
	}
	for _, want := range []string{"freshness: stale\n", "changed since index: the same 2 files as in an earlier answer\n", "verdict: "} {
		if !strings.Contains(second, want) {
			t.Errorf("the second answer lacks %q:\n%s", want, second)
		}
	}

	changed = []string{"other/a.go", "other/c.go"}
	if third := ask("leaf"); !strings.Contains(third, "changed since index: 2 files: other/a.go, other/c.go\n") {
		t.Errorf("another set of changed files is not named:\n%s", third)
	}
}

// fresh: true is for an agent that lost its copy, so it sends everything.
func TestFreshSendsTheStandingText(t *testing.T) {
	parallelTest(t)
	changed := []string{"other/a.go"}
	fs := staleServer(t, &changed)
	args := map[string]any{"name": "leaf"}
	callTool(t, fs.sess, "explore", args)
	if held := resultText(callTool(t, fs.sess, "explore", args)); !strings.Contains(held, "the same 1 file as") {
		t.Fatalf("nothing was left out of the repeat:\n%s", held)
	}
	args["fresh"] = true
	if again := resultText(callTool(t, fs.sess, "explore", args)); !strings.Contains(again, "changed since index: 1 file: other/a.go\n") || !strings.Contains(again, "provenance: ") {
		t.Errorf("fresh: true left standing text out:\n%s", again)
	}
}

// By the 33rd answer the conversation has probably been compacted.
func TestStandingTextIsSentAgainAfterTheWindow(t *testing.T) {
	parallelTest(t)
	l := newSessionLedger()
	next := func() string {
		r := &Response{Provenance: &Provenance{Freshness: FreshnessStale, ChangedOnDisk: 1, ChangedFiles: []string{"a.go"}, Caveat: strings.Repeat("caveat ", 20)}}
		l.deliverStanding("p", r, true)
		return r.RenderText()
	}
	next()
	for i := 1; i <= maxCallsRetained; i++ {
		if text := next(); strings.Contains(text, "provenance: ") {
			t.Fatalf("answer %d repeats the caveat:\n%s", i+1, text)
		}
	}
	if text := next(); !strings.Contains(text, "provenance: caveat") || !strings.Contains(text, "1 file: a.go") {
		t.Errorf("the caveat was not sent again:\n%s", text)
	}
}

// An answer replaced by not_modified never reached the agent, so what it was
// the first to say must still be said.
func TestNotModifiedDoesNotCountAsSent(t *testing.T) {
	parallelTest(t)
	changed := []string{}
	fs := staleServer(t, &changed, withProfile(config.MCPCompact))
	args := map[string]any{"action": "callers", "name": "leaf"}
	text := resultText(callTool(t, fs.sess, "graphlume", args))
	_, tag, _ := strings.Cut(text, "etag: ")
	tag, _, _ = strings.Cut(tag, "\n")
	args["if_none_match"] = tag
	changed = []string{"other/a.go"}
	callTool(t, fs.sess, "graphlume", args)
	after := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "callers", "name": "middle"}))
	if !strings.Contains(after, "changed since index: 1 file: other/a.go\n") {
		t.Errorf("the changed file was never named:\n%s", after)
	}
}

// A batch says once what holds for all its items, and that once is not spent
// on the items' own answers, which it does not carry.
func TestABatchStillSendsTheStandingText(t *testing.T) {
	parallelTest(t)
	changed := []string{"other/a.go"}
	fs := staleServer(t, &changed, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "batch", "items": []any{
		map[string]any{"action": "callers", "args": map[string]any{"name": "leaf"}},
		map[string]any{"action": "callers", "args": map[string]any{"name": "middle"}},
	}}))
	if !strings.Contains(text, "changed since index: 1 file: other/a.go\n") || !strings.Contains(text, "provenance: ") {
		t.Errorf("the batch lacks what its items' answers would have said:\n%s", text)
	}
}

// A stateless server cannot tell one conversation from another.
func TestStatelessServerRepeatsStandingText(t *testing.T) {
	parallelTest(t)
	changed := []string{"other/a.go"}
	fs := staleServer(t, &changed, func(d *Deps) { d.SessionMode = SessionModeStateless })
	args := map[string]any{"name": "leaf"}
	a, b := resultText(callTool(t, fs.sess, "callers", args)), resultText(callTool(t, fs.sess, "callers", args))
	if a != b || !strings.Contains(b, "changed since index: 1 file: other/a.go\n") {
		t.Errorf("a stateless server left standing text out:\n%s\n---\n%s", a, b)
	}
}

// Advice about what not to conclude is given with every answer it is about.
func TestAdviceOnAnIncompleteAnswerIsAlwaysGiven(t *testing.T) {
	parallelTest(t)
	l := newSessionLedger()
	for i := range 3 {
		r := &Response{Verdict: &Verdict{Status: VerdictIncomplete, NextStep: strings.Repeat("conclude nothing ", 8)}}
		l.deliverStanding("p", r, true)
		if !strings.Contains(r.RenderText(), "next_step: conclude nothing") {
			t.Errorf("answer %d of an incomplete list lacks its advice", i+1)
		}
	}
}

func TestANoteIsNotRepeatedUnderAnotherLabel(t *testing.T) {
	parallelTest(t)
	body := strings.Repeat("the name occurs elsewhere ", 6)
	r := &Response{Notes: []string{"INCOMPLETE FOR THIS SYMBOL — " + body, "NOT VISIBLE (name_in_unrecorded_places): " + body, "NOT VISIBLE (other): " + strings.Repeat("something else ", 10)}}
	text := r.RenderText()
	if strings.Count(text, strings.TrimSpace(body)) != 1 || !strings.Contains(text, "NOT VISIBLE (name_in_unrecorded_places): as said above.") ||
		!strings.Contains(text, "NOT VISIBLE (other): something else") {
		t.Errorf("notes rendered as:\n%s", text)
	}
}

func TestMostTag(t *testing.T) {
	parallelTest(t)
	rows := func(conf ...string) (out []Item) {
		for _, c := range conf {
			out = append(out, Item{Kind: "test", Name: "T", Path: "a_test.go", Confidence: c})
		}
		return out
	}
	for _, grouped := range []bool{false, true} {
		r := &Response{groupSites: grouped, Items: rows("high", "high", "high", "high", "high", "low")}
		text := r.RenderText()
		if strings.Count(text, "[confidence=high]") != 1 || strings.Count(text, "[confidence=low]") != 1 || !strings.Contains(text, "rows without a tag: [confidence=high]\n") {
			t.Errorf("grouped=%v:\n%s", grouped, text)
		}
	}
	// A row with no confidence would read as having the common one.
	if m := mostTag(rows("high", "high", "high", "high", "high", "")); m != "" {
		t.Errorf("mostTag with an unrated row = %q", m)
	}
	if m := mostTag(rows("high", "high", "high", "high", "low")); m != "" {
		t.Errorf("mostTag of four = %q", m)
	}
}

// A helper agent shares its parent's connection and none of its context: what
// the parent was sent is sent to the helper too, and each is then spared its
// own repeats. A batch passes on who asked.
func TestAHelperAgentIsSentWhatItsParentWas(t *testing.T) {
	parallelTest(t)
	changed := []string{"other/a.go"}
	fs := staleServer(t, &changed, func(d *Deps) {
		d.CallerOf = func(callID string) (string, string) {
			agent, _, _ := strings.Cut(callID, "/")
			return agent, ""
		}
	})
	ask := func(callID, tool string, args map[string]any) string {
		t.Helper()
		res, err := fs.sess.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: args, Meta: sdk.Meta{callIDMeta: callID}})
		if err != nil {
			t.Fatal(err)
		}
		return resultText(res)
	}
	leaf := map[string]any{"name": "leaf"}
	const standing, held = "changed since index: 1 file: other/a.go\n", "the same 1 file as"
	for _, c := range []struct{ call, want string }{
		{"/1", standing}, {"/2", held}, {"helper/1", standing}, {"helper/2", held}, {"other/1", standing}, {"/3", held}, {"helper/3", held},
	} {
		if got := ask(c.call, "explore", leaf); !strings.Contains(got, c.want) {
			t.Errorf("call %q lacks %q:\n%s", c.call, c.want, got)
		}
	}
}

// A conversation that was compacted holds nothing it was sent before: the
// first call that carries a new mark is sent everything again, and so is no
// other agent's on the same connection.
func TestACompactedConversationIsSentEverythingAgain(t *testing.T) {
	parallelTest(t)
	changed := []string{"other/a.go"}
	fs := staleServer(t, &changed, func(d *Deps) {
		// A call is named agent/mark/n.
		d.CallerOf = func(callID string) (string, string) {
			p := strings.Split(callID, "/")
			return p[0], p[1]
		}
	})
	ask := func(callID, tool string, args map[string]any) string {
		t.Helper()
		res, err := fs.sess.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: args, Meta: sdk.Meta{callIDMeta: callID}})
		if err != nil {
			t.Fatal(err)
		}
		return resultText(res)
	}
	const standing, held = "changed since index: 1 file: other/a.go\n", "the same 1 file as"
	for _, c := range []struct{ call, want string }{
		{"//1", standing}, {"//2", held}, {"helper//1", standing},
		{"/m1/3", standing}, {"/m1/4", held}, // compacted, then told
		{"helper//2", held},                  // the helper was not
		{"/m2/5", standing}, {"/m2/6", held}, // compacted again
		{"//7", held}, // a call whose note was lost says nothing new
		{"/m2/8", held},
		{"helper/m3/3", standing}, {"/m2/9", held},
	} {
		if got := ask(c.call, "explore", map[string]any{"name": "leaf"}); !strings.Contains(got, c.want) {
			t.Errorf("call %q lacks %q:\n%s", c.call, c.want, got)
		}
	}
}

// Source withheld from a conversation that holds it is served whole once the
// conversation was compacted.
func TestACompactionBringsWithheldSourceBack(t *testing.T) {
	parallelTest(t)
	l := newSessionLedger()
	answer := func() *Response {
		return &Response{IndexRevision: 1, Items: []Item{{Kind: "function", Name: "F", Path: "a.go", Line: 1,
			Excerpt: strings.Repeat("some line of source code, long enough to matter\n", 40)}}}
	}
	send := func(mark string) (withheld bool) {
		l.forget(mark)
		r := answer()
		l.apply("p", r)
		return r.Items[0].Elided != ""
	}
	for i, c := range []struct {
		mark string
		want bool
	}{{"", false}, {"", true}, {"m1", false}, {"m1", true}, {"", true}, {"m2", false}, {"m2", true}} {
		if got := send(c.mark); got != c.want {
			t.Errorf("call %d with mark %q: withheld=%v, want %v", i, c.mark, got, c.want)
		}
	}
}
