package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
	"github.com/sutrakam/graphlume/internal/verify"
	"github.com/sutrakam/graphlume/pkg/model"
)

func TestPostToolRecordsFocusAndReads(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	g := &Global{}
	now := time.Unix(1_800_000_000, 0)
	mcp := `{"session_id":"s1","cwd":"` + root + `","hook_event_name":"PostToolUse","tool_name":"mcp__graphlume__explore",
	  "tool_input":{"name":"Charge"},"tool_response":{"structuredContent":{"items":[{"path":"billing/charge.go","line":120}]}}}`
	postTool(context.Background(), g, strings.NewReader(mcp), now)
	big := filepath.Join(root, "big.go")
	read := `{"session_id":"s1","cwd":"` + root + `","hook_event_name":"PostToolUse","tool_name":"Read",
	  "tool_input":{"file_path":"` + big + `","offset":10,"limit":20},"tool_response":"` + strings.Repeat("x", 600) + `"}`
	postTool(context.Background(), g, strings.NewReader(read), now)

	l, err := hookledger.OpenReadOnly(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	f, ok, err := l.LastFocus(context.Background(), "s1", hookledger.PathKey("billing/charge.go"), now)
	if err != nil || !ok || f.Line != 120 {
		t.Fatalf("focus: %+v %v %v", f, ok, err)
	}
	reads, err := l.ReadsSince(context.Background(), now)
	if err != nil || len(reads) != 1 || !reads[0].Ranged || reads[0].Bytes < 600 || reads[0].Hash != hookledger.FileKey(root, big) {
		t.Fatalf("reads: %+v %v", reads, err)
	}
}

// Outside a project, with bad input or no session, nothing is written and
// nothing fails.
func TestPostToolIsSilentOnAnythingElse(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	for _, in := range []string{``, `{`, `{"tool_name":"Read","cwd":"` + root + `"}`,
		`{"session_id":"s","cwd":"` + root + `","tool_name":"Read","tool_input":{"file_path":"x"}}`} {
		postTool(context.Background(), &Global{}, strings.NewReader(in), time.Unix(1, 0))
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir)); !os.IsNotExist(err) {
		t.Fatalf("post-tool created %s outside a project: %v", IndexDir, err)
	}
}

// In enrich mode a Read of a partly parsed file gets a PostToolUse note; in
// the default mode, and for a file the index does not know, nothing.
func TestPostToolReadCoverageNoteIsOptIn(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	read := `{"session_id":"s1","cwd":"` + root + `","tool_name":"Read","tool_input":{"file_path":"` + filepath.Join(root, "a.go") + `"},"tool_response":"x"}`
	for _, mode := range []string{"deny", "enrich"} {
		cfg := "hook_mode = \"" + mode + "\"\n"
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(hookrouter.ConfigFile)), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		// No index: nothing is known about the file, so nothing is added.
		if out := postTool(context.Background(), &Global{}, strings.NewReader(read), time.Unix(1, 0)); len(out) != 0 {
			t.Errorf("%s: %s", mode, out)
		}
	}
}

// postToolEdit runs the post-tool hook on an edit event for file under ctx.
func postToolEdit(t *testing.T, ctx context.Context, root, tool, file string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"session_id": "sess-1", "cwd": root, "hook_event_name": "PostToolUse",
		"tool_name": tool, "tool_input": map[string]any{"file_path": file}, "tool_response": map[string]any{"success": true}})
	if err != nil {
		t.Fatal(err)
	}
	out, errOut, err := runHookContext(t, ctx, root, bytes.NewReader(b), "hook", "post-tool")
	if err != nil || errOut != "" {
		t.Fatalf("post-tool: %v %q", err, errOut)
	}
	return out
}

// After an edit the post-tool hook names the callers a changed signature may
// have broken, and says nothing for a body-only edit, an unindexed file, or
// past its bound.
func TestPostToolEditNamesBrokenCallers(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	charge := filepath.Join(root, "billing", "charge.go")
	write := func(p, body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// A body-only edit changes nothing a caller binds to.
	write(charge, "package billing\n\n// ChargeCard charges a card once.\nfunc ChargeCard(amount int) error {\n\tif amount == 0 {\n\t\treturn nil\n\t}\n\treturn retryCharge(amount)\n}\n\nfunc retryCharge(amount int) error { return nil }\n")
	if out := postToolEdit(t, hookUntimed(), root, "Edit", charge); out != "" {
		t.Errorf("body-only edit: %s", out)
	}

	// A file the index does not hold.
	fresh := filepath.Join(root, "billing", "fresh.go")
	write(fresh, "package billing\n\nfunc Fresh(a, b int) int { return a + b }\n")
	if out := postToolEdit(t, hookUntimed(), root, "Write", fresh); out != "" {
		t.Errorf("unindexed file: %s", out)
	}

	// ChargeCard gains a parameter: both its callers, in other files, may break.
	write(charge, "package billing\n\n// ChargeCard charges a card once.\nfunc ChargeCard(amount int, currency string) error {\n\treturn retryCharge(amount)\n}\n\nfunc retryCharge(amount int) error { return nil }\n")

	// Past the decide bound: nothing, and the hook still exits 0.
	timed := context.WithValue(context.Background(), hookTimesKey{},
		hookTimes{input: time.Minute, wall: time.Minute, decide: time.Nanosecond, record: time.Minute})
	if out := postToolEdit(t, timed, root, "Edit", charge); out != "" {
		t.Errorf("past the bound: %s", out)
	}

	for _, tool := range []string{"Edit", "MultiEdit", "Write"} {
		out := postToolEdit(t, hookUntimed(), root, tool, charge)
		var a struct {
			Hook struct {
				Event   string `json:"hookEventName"`
				Context string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if err := json.Unmarshal([]byte(out), &a); err != nil {
			t.Fatalf("%s: %v: %q", tool, err, out)
		}
		c := a.Hook.Context
		if a.Hook.Event != "PostToolUse" || !strings.Contains(c, "2 callers of ChargeCard may now be broken") ||
			!strings.Contains(c, "parameter count changed from 1 to 2") ||
			!strings.Contains(c, "billing/refund.go:3") || !strings.Contains(c, "billing/settle.go:304") {
			t.Errorf("%s: %s", tool, out)
		}
	}

	// The edit's own file is not one an edit event records anything for.
	if _, err := os.Stat(filepath.Join(root, IndexDir, "hooks.db")); err == nil {
		l, err := hookledger.OpenReadOnly(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		reads, err := l.ReadsSince(context.Background(), time.Unix(0, 0))
		if err != nil || len(reads) != 0 {
			t.Errorf("an edit recorded reads: %+v %v", reads, err)
		}
	}
}

// Removing or renaming a called function names its callers.
func TestPostToolEditNamesCallersOfARemovedFunction(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	charge := filepath.Join(root, "billing", "charge.go")
	if err := os.WriteFile(charge, []byte("package billing\n\nfunc ChargeCardOnce(amount int) error {\n\treturn retryCharge(amount)\n}\n\nfunc retryCharge(amount int) error { return nil }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := postToolEdit(t, hookUntimed(), root, "Edit", charge)
	if !strings.Contains(out, "2 callers of ChargeCard may now be broken (it was removed or renamed)") {
		t.Errorf("removed: %s", out)
	}
}

// The note names at most 10 call sites per definition and counts the rest.
func TestPostToolEditNoteCapsCallSites(t *testing.T) {
	parallelTest(t)
	var broken []verify.BrokenCaller
	for i := range 13 {
		broken = append(broken, verify.BrokenCaller{Callee: "Save", Reason: "parameter count changed from 1 to 2",
			Caller: verify.Caller{Name: "c", Path: "a.go", Line: i + 1, Confidence: model.ConfidenceExact}})
	}
	broken = append(broken, verify.BrokenCaller{Callee: "Drop", Removed: true, Reason: "removed",
		Caller: verify.Caller{Name: "d", Path: "b\n.go", Line: 7, Confidence: model.ConfidenceHigh}})
	got := brokenCallersText(broken)
	want := "GraphLume: 13 callers of Save may now be broken (parameter count changed from 1 to 2): " +
		"a.go:1, a.go:2, a.go:3, a.go:4, a.go:5, a.go:6, a.go:7, a.go:8, a.go:9, a.go:10 and 3 more\n" +
		"GraphLume: 1 caller of Drop may now be broken (it was removed or renamed): b .go:7"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// A Read is sent once to a conversation while its lines stay the same: the
// two hooks as Claude Code runs them, with a compaction in between.
func TestARepeatedReadIsSentOnce(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	if err := os.Mkdir(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	src := strings.Repeat("a line of the file that is not indexed at all\n", 400)
	path := filepath.Join(root, "notes.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	g := &Global{}
	ctx := context.WithValue(context.Background(), hookTimesKey{}, hookTimes{input: time.Minute, wall: time.Minute, decide: time.Minute, record: time.Minute})
	event := func(agent string, more map[string]any) *bytes.Reader {
		m := map[string]any{"session_id": "s1", "cwd": root, "tool_name": "Read", "tool_input": map[string]any{"file_path": path}}
		if agent != "" {
			m["agent_id"] = agent
		}
		for k, v := range more {
			m[k] = v
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return bytes.NewReader(b)
	}
	// In the past, since the ledger keeps whole seconds and a note given in
	// the second of the Read is taken to be older than it.
	when := time.Now().Add(-time.Minute)
	read := func(agent string) (shortened bool) {
		t.Helper()
		answer, done := preTool(ctx, g, event(agent, nil))
		done()
		if len(answer) > 0 {
			if !bytes.Contains(answer, []byte("you already read lines 1-400")) {
				t.Fatalf("answer %s", answer)
			}
			return true
		}
		postTool(ctx, g, event(agent, map[string]any{"tool_response": map[string]any{"type": "text", "file": map[string]any{"content": src}}}), when)
		return false
	}
	for i, want := range []struct {
		agent     string
		shortened bool
	}{{"", false}, {"", true}, {"helper", false}, {"helper", true}, {"", false}} {
		if got := read(want.agent); got != want.shortened {
			t.Fatalf("read %d by %q: shortened=%v", i, want.agent, got)
		}
	}
	when = time.Now().Add(time.Minute)
	if read("") {
		t.Fatal("asked again after the note, the Read was shortened")
	}
	freshnessAnswer(ctx, g, strings.NewReader(`{"hook_event_name":"SessionStart","source":"compact","session_id":"s1","cwd":`+strconv.Quote(root)+`}`),
		func(context.Context, string) string { return "" })
	if read("") {
		t.Error("after a compaction the Read was shortened")
	}
	if !read("") {
		t.Error("read after the compaction, the repeat was sent whole")
	}
}

func TestCallerHookNotesHelpersOnly(t *testing.T) {
	isolateHome(t)
	event := func(tool, agent, id string) *strings.Reader {
		return strings.NewReader(`{"session_id":"s1","tool_name":"` + tool + `","agent_id":"` + agent + `","tool_use_id":"` + id + `"}`)
	}
	noteCaller(&Global{}, event("mcp__graphlume__explore", "helper", "t1"), time.Now())
	noteCaller(&Global{}, event("mcp__graphlume__explore", "", "t2"), time.Now())
	noteCaller(&Global{}, event("Read", "helper", "t3"), time.Now())
	noteCaller(&Global{hookReadOnly: true}, event("mcp__graphlume__explore", "helper", "t4"), time.Now())
	noteCaller(&Global{}, strings.NewReader("not JSON"), time.Now())
	if got, forgot := hookledger.Caller("t1"); got != hookledger.AgentKey("helper") || forgot != "" {
		t.Errorf("the helper's call is noted as %q %q", got, forgot)
	}
	for _, id := range []string{"t2", "t3", "t4"} {
		if got, forgot := hookledger.Caller(id); got != "" || forgot != "" {
			t.Errorf("call %s is noted as %q %q", id, got, forgot)
		}
	}
}

// The SessionStart hook's word that a conversation was compacted reaches the
// server with that conversation's next calls, and with no other's.
func TestACompactionIsPassedOnWithTheSessionsCalls(t *testing.T) {
	isolateHome(t)
	calls := 0
	forgot := func(session, agent string) string {
		t.Helper()
		calls++
		id := "call" + strconv.Itoa(calls)
		noteCaller(&Global{}, strings.NewReader(`{"session_id":"`+session+`","tool_name":"mcp__graphlume__explore","agent_id":"`+agent+`","tool_use_id":"`+id+`"}`), time.Now())
		who, mark := hookledger.Caller(id)
		if (who != "") != (agent != "") {
			t.Errorf("session %s, agent %q: noted as %q", session, agent, who)
		}
		return mark
	}
	start := func(g *Global, source, session string) {
		t.Helper()
		// No project: the server the session talks to can serve another one.
		freshnessAnswer(context.Background(), g, strings.NewReader(`{"hook_event_name":"SessionStart","source":"`+source+`","session_id":"`+session+`","cwd":`+strconv.Quote(t.TempDir())+`}`),
			func(context.Context, string) string { return "" })
	}
	start(&Global{}, "startup", "s1")
	start(&Global{hookReadOnly: true}, "compact", "s1")
	if m := forgot("s1", ""); m != "" {
		t.Errorf("a session that was not compacted has the mark %q", m)
	}
	last := ""
	for _, source := range []string{"compact", "clear", "resume"} {
		start(&Global{}, source, "s1")
		m := forgot("s1", "")
		if m == "" || m == last {
			t.Errorf("after %s the mark is %q, was %q", source, m, last)
		}
		if again := forgot("s1", ""); again != m {
			t.Errorf("after %s the next call has the mark %q, not %q", source, again, m)
		}
		last = m
	}
	if m := forgot("s2", ""); m != "" {
		t.Errorf("another session has the mark %q", m)
	}
	if m := forgot("s1", "helper"); m != "" {
		t.Errorf("a helper agent of the session, which was not compacted, has the mark %q", m)
	}
}
