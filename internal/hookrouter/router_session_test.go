package hookrouter

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
)

type fakeLedger struct {
	denied   map[string]bool   // hash
	focus    map[string]int    // path key -> line
	narrowed map[string]bool   // hash
	wdenied  map[string]bool   // hash
	shown    map[string]string // hash and range -> content hash
}

// key is the ledger's name for path as a call of r with no cwd gives it.
func key(r *Router, path string) string { return hookledger.FileKey(r.Root, path) }

func (f *fakeLedger) DeniedRead(_ context.Context, _, hash string) bool { return f.denied[hash] }
func (f *fakeLedger) Focus(_ context.Context, _, key string) (int, bool) {
	l, ok := f.focus[key]
	return l, ok
}
func (f *fakeLedger) NarrowedUnread(_ context.Context, _, hash string) bool { return f.narrowed[hash] }
func (f *fakeLedger) WriteDenied(_ context.Context, _, hash string) bool    { return f.wdenied[hash] }

func (f *fakeLedger) Shown(_ context.Context, _, hash string, offset, limit int) (string, int64, bool) {
	c, ok := f.shown[fmt.Sprint(hash, offset, limit)]
	return c, 20_000, ok
}

func sessionRouter(t *testing.T, l *fakeLedger) *Router {
	r := router(t, &fakeIndex{files: map[string]*hookindex.File{"big.go": longFile(900)}}, Rules{})
	r.Ledger = func(context.Context) SessionLedger { return l }
	return r
}

func sessionRead() Input {
	in := read()
	in.SessionID = "s1"
	return in
}

// Line 85 of big.go is inside Refund (82-90): the outline opens with that range.
func TestReadOutlineNamesTheTarget(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{focus: map[string]int{hookledger.PathKey("big.go"): 85}})
	out, _, _ := r.Dispatch(context.Background(), sessionRead())
	if out == nil || out.Hook.Decision != "" || out.Hook.Input == nil {
		t.Fatalf("not narrowed: %+v", out)
	}
	first := strings.SplitN(out.Hook.Context, "\n", 2)[0]
	for _, want := range []string{"Refund", "lines 82-90", "offset=82 limit=9"} {
		if !strings.Contains(first, want) {
			t.Errorf("first line lacks %q: %s", want, first)
		}
	}
	if !strings.Contains(out.Hook.Context, "12-80  function") {
		t.Error("the outline is gone")
	}
}

func TestReadWithoutFocusIsTheOutline(t *testing.T) {
	r := sessionRouter(t, &fakeLedger{})
	out, _, _ := r.Dispatch(context.Background(), sessionRead())
	if out == nil || !strings.HasPrefix(out.Hook.Context, "GraphLume: big.go has 900 lines") {
		t.Fatalf("%+v", out)
	}
}

// The agent asked again for the whole file after an outline: let it through.
func TestSecondWholeFileReadPasses(t *testing.T) {
	l := &fakeLedger{}
	r := sessionRouter(t, l)
	l.denied = map[string]bool{key(r, "big.go"): true}
	out, row, record := r.Dispatch(context.Background(), sessionRead())
	if out != nil || !record || row.Route != hookledger.RoutePassthrough {
		t.Fatalf("out=%+v row=%+v", out, row)
	}
}

// With no session id nothing is known of earlier calls.
func TestNoSessionNoLedger(t *testing.T) {
	l := &fakeLedger{}
	r := sessionRouter(t, l)
	l.denied = map[string]bool{key(r, "big.go"): true}
	if out, _, _ := r.Dispatch(context.Background(), read()); out == nil {
		t.Fatal("a sessionless Read was let through on another session's deny")
	}
}

// TOK F5: a search for an indexed name is never denied. A deny answered the
// question the index can answer and told an agent that wanted the text to ask
// again, which is a second tool call; the search acts on nothing stale by
// running. So in every output mode it runs as asked: no decision, no changed
// input, the definitions and callers as added context, and a row that says
// nothing was kept out.
func TestGrepForAnIndexedNameRunsWithTheAnswerAdded(t *testing.T) {
	sym := hookindex.Symbol{Name: "ChargeCard", Kind: "function", Path: "billing/charge.go", Start: 4, End: 9, TotalCallers: 9}
	for _, hookMode := range []string{ModeDeny, ModeEnrich} {
		for _, mode := range []string{"", "files_with_matches", "content"} {
			in := Input{SessionID: "s1", ToolName: "Grep", ToolInput: map[string]any{"pattern": "ChargeCard"}}
			if mode != "" {
				in.ToolInput["output_mode"] = mode
			}
			r := router(t, &fakeIndex{syms: map[string][]hookindex.Symbol{"ChargeCard": {sym}}}, Rules{})
			r.Config.HookMode = hookMode
			out, row, record := r.Dispatch(context.Background(), in)
			if out == nil || !record || row.Route != hookledger.RouteGrep {
				t.Fatalf("%s, output_mode %q: not answered: %+v %+v", hookMode, mode, out, row)
			}
			if h := out.Hook; h.Decision != "" || h.Reason != "" || h.Input != nil {
				t.Errorf("%s, output_mode %q: the search does not run as asked: %+v", hookMode, mode, h)
			}
			for _, want := range []string{"billing/charge.go:4", "runs as asked", "SOURCE EVIDENCE"} {
				if !strings.Contains(out.Hook.Context, want) {
					t.Errorf("%s, output_mode %q: the added context lacks %q:\n%s", hookMode, mode, want, out.Hook.Context)
				}
			}
			if strings.Contains(out.Hook.Context, `\b`) {
				t.Errorf("%s, output_mode %q: the answer still sends the agent to a second search:\n%s", hookMode, mode, out.Hook.Context)
			}
			if row.Raw != 0 || row.Compressed != int64(len(out.Hook.Context)) {
				t.Errorf("%s, output_mode %q: raw %d compressed %d; the search ran, so nothing was kept out and the context (%d bytes) was shown",
					hookMode, mode, row.Raw, row.Compressed, len(out.Hook.Context))
			}
		}
	}
}

// The denies that remain are guards, not answers: a Write of a file the
// session saw only in part (the interlock), and a Read of command output that
// is not a redacted log. Nothing the index knows denies a call.
func TestOnlyTheGuardsDeny(t *testing.T) {
	ix := &fakeIndex{
		files: map[string]*hookindex.File{"big.go": longFile(900)},
		syms:  map[string][]hookindex.Symbol{"ChargeCard": {{Name: "ChargeCard", Kind: "function", Path: "billing/charge.go", Start: 4, End: 9}}},
	}
	for _, hookMode := range []string{ModeDeny, ModeEnrich} {
		r := router(t, ix, Rules{})
		r.Config.HookMode = hookMode
		for name, in := range map[string]Input{
			"Read of a long file":      read(),
			"Grep for an indexed name": {SessionID: "s1", ToolName: "Grep", ToolInput: map[string]any{"pattern": "ChargeCard"}},
			"Glob for an indexed name": {SessionID: "s1", ToolName: "Glob", ToolInput: map[string]any{"pattern": "**/ChargeCard*.go"}},
			"grep through the shell":   bash("grep -rn ChargeCard ."),
			"rg through the shell":     bash("rg ChargeCard"),
			"a wrapped command":        bash("go test ./..."),
		} {
			if out, _, _ := r.Dispatch(context.Background(), in); out != nil && out.Hook.Decision != "" {
				t.Errorf("%s, %s: decided %q: %s", hookMode, name, out.Hook.Decision, out.Hook.Reason)
			}
		}
	}
}

// TOK F2: the text search the guard's answer used to name, and the same
// search narrowed so the guard lets it by, are kept under the name's hash, so
// a ledger from when the guard denied shows that the search ran after the
// answer.
func TestTextSearchForAnAnsweredNameIsKeptUnderTheName(t *testing.T) {
	r := router(t, &fakeIndex{syms: map[string][]hookindex.Symbol{"ChargeCard": {{Name: "ChargeCard", Kind: "function", Path: "a.go", Start: 1, End: 2}}}}, Rules{})
	name := hookledger.Hash("ChargeCard")
	for _, in := range []map[string]any{
		{"pattern": `\bChargeCard\b`},
		{"pattern": "ChargeCard", "glob": "*.go"},
		{"pattern": "ChargeCard", "output_mode": "count"},
	} {
		out, row, record := r.Dispatch(context.Background(), Input{SessionID: "s1", ToolName: "Grep", ToolInput: in})
		if out != nil || !record || row.Route != hookledger.RoutePassthrough || row.Hash != name {
			t.Errorf("%v: out %+v route %s, kept under the name: %v", in, out, row.Route, row.Hash == name)
		}
	}
	// Another search is another hash.
	for _, p := range []string{`\bChargeCard`, `ChargeCard\b`, `\bCharge.*\b`, `\b\b`} {
		_, row, _ := r.Dispatch(context.Background(), Input{SessionID: "s1", ToolName: "Grep", ToolInput: map[string]any{"pattern": p}})
		if row.Hash != hookledger.Hash(p) {
			t.Errorf("%s was kept under another hash", p)
		}
	}
}
