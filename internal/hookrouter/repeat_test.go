package hookrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// repeatFixture is a router over a real file of 400 long lines, whose ledger
// says the session read it with this offset and limit.
func repeatFixture(t *testing.T, offset, limit int) (*Router, *fakeLedger, Input) {
	t.Helper()
	root := t.TempDir()
	var b strings.Builder
	for i := 1; i <= 400; i++ {
		fmt.Fprintf(&b, "line %d %s\n", i, strings.Repeat("x", 60))
	}
	path := filepath.Join(root, "long.go")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	l := &fakeLedger{}
	r := &Router{Root: root, Config: DefaultConfig(), Ledger: func(context.Context) SessionLedger { return l }}
	text, _, _ := readLines([]byte(b.String()), offset, limit)
	l.shown = map[string]string{fmt.Sprint(key(r, "long.go"), offset, limit): hookledger.Hash(text)}
	in := Input{SessionID: "s1", CWD: root, ToolName: "Read", ToolInput: map[string]any{"file_path": path}}
	if offset > 0 {
		in.ToolInput["offset"] = json.Number(fmt.Sprint(offset))
	}
	if limit > 0 {
		in.ToolInput["limit"] = json.Number(fmt.Sprint(limit))
	}
	return r, l, in
}

func TestRepeatedReadIsNotSentTwice(t *testing.T) {
	for _, c := range []struct{ offset, limit, first, last int }{{0, 0, 1, 400}, {100, 200, 100, 299}, {150, 0, 150, 400}} {
		r, _, in := repeatFixture(t, c.offset, c.limit)
		out, row, record := r.Dispatch(context.Background(), in)
		if out == nil || !record {
			t.Fatalf("%+v: the repeat was sent whole", c)
		}
		if out.Hook.Decision != "" || out.Hook.Input["offset"] != c.first || out.Hook.Input["limit"] != 1 {
			t.Errorf("%+v: %+v", c, out.Hook)
		}
		if !strings.Contains(out.Hook.Context, fmt.Sprintf("lines %d-%d", c.first, c.last)) || !strings.Contains(out.Hook.Context, "same Read again") {
			t.Errorf("%+v: note %q", c, out.Hook.Context)
		}
		// Not a narrowed Read to the Write interlock: the session has the file.
		if row.Route != hookledger.RouteRead || row.Rewritten || row.Raw < 19_000 || row.Raw >= 20_000 {
			t.Errorf("%+v: row %+v", c, row)
		}
	}
}

func TestRepeatedReadGoesThrough(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Router, *fakeLedger, *Input){
		"the file changed": func(t *testing.T, r *Router, _ *fakeLedger, _ *Input) {
			p := filepath.Join(r.Root, "long.go")
			b, err := os.ReadFile(p) //nolint:gosec // the fixture
			if err == nil {
				err = os.WriteFile(p, []byte(strings.Replace(string(b), "line 200 ", "line 2OO ", 1)), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
		},
		"never read":         func(_ *testing.T, _ *Router, l *fakeLedger, _ *Input) { l.shown = nil },
		"another range":      func(_ *testing.T, _ *Router, _ *fakeLedger, in *Input) { in.ToolInput["limit"] = json.Number("300") },
		"no session":         func(_ *testing.T, _ *Router, _ *fakeLedger, in *Input) { in.SessionID = "" },
		"agent not known":    func(_ *testing.T, _ *Router, _ *fakeLedger, in *Input) { in.AgentUnknown = true },
		"enrich mode":        func(_ *testing.T, r *Router, _ *fakeLedger, _ *Input) { r.Config.HookMode = ModeEnrich },
		"the guard is off":   func(_ *testing.T, r *Router, _ *fakeLedger, _ *Input) { r.Config.ReadGuard = false },
		"a range not a size": func(_ *testing.T, _ *Router, _ *fakeLedger, in *Input) { in.ToolInput["limit"] = "many" },
	} {
		t.Run(name, func(t *testing.T) {
			r, l, in := repeatFixture(t, 100, 200)
			change(t, r, l, &in)
			if out, _, _ := r.Dispatch(context.Background(), in); out != nil {
				t.Errorf("answered: %+v", out.Hook)
			}
		})
	}
	r, l, in := repeatFixture(t, 100, 20)
	if out, _, _ := r.Dispatch(context.Background(), in); out != nil || len(l.shown) == 0 {
		t.Errorf("a small Read was answered: %+v", out)
	}
}

// Only a result that is exactly the lines asked for is kept as read.
func TestShownByWantsTheWholeRange(t *testing.T) {
	r, _, in := repeatFixture(t, 0, 0)
	src, err := os.ReadFile(filepath.Join(r.Root, "long.go"))
	if err != nil {
		t.Fatal(err)
	}
	post := func(content string, input map[string]any) hookledger.Part {
		raw, err := json.Marshal(map[string]any{"type": "text", "file": map[string]any{"content": content}})
		if err != nil {
			t.Fatal(err)
		}
		return ShownBy(r.Root, PostInput{ToolName: "Read", CWD: r.Root, ToolInput: input, ToolResponse: raw})
	}
	whole, _, _ := readLines(src, 0, 0)
	if got := post(string(src), in.ToolInput); got.Hash != hookledger.Hash(whole) || got.Offset != 0 || got.Limit != 0 {
		t.Errorf("the whole file: %+v", got)
	}
	// The hook narrowed the Read, or Claude Code cut it, and the input says
	// the whole file: the agent did not get it.
	if got := post(string(src[:12_000]), in.ToolInput); got.Hash != "" {
		t.Errorf("part of the file was kept as all of it: %+v", got)
	}
	if got := post(strings.Replace(string(src), "line 7 ", "line 8 ", 1), in.ToolInput); got.Hash != "" {
		t.Errorf("text the file does not have was kept: %+v", got)
	}
	if got := post(string(src), map[string]any{"file_path": filepath.Join(r.Root, "gone.go")}); got.Hash != "" {
		t.Errorf("a file that is not there: %+v", got)
	}
}

// A helper agent has the session id of its parent and none of its context.
func TestAHelperAgentIsAConversationOfItsOwn(t *testing.T) {
	read := func(agent string) string {
		in, err := ReadInput(strings.NewReader(`{"session_id":"s1","agent_id":"` + agent + `"}`))
		if err != nil {
			t.Fatal(err)
		}
		post, err := ReadPostInput(strings.NewReader(`{"session_id":"s1","agent_id":"` + agent + `"}`))
		if err != nil || post.SessionID != in.SessionID {
			t.Fatalf("the two hooks name %q differently: %q and %q, %v", agent, in.SessionID, post.SessionID, err)
		}
		return in.SessionID
	}
	main, a, b := read(""), read("a1"), read("b2")
	if main != "s1" || a == main || a == b || hookledger.MainSession(a) != "s1" {
		t.Errorf("main %q, helpers %q and %q", main, a, b)
	}
}
