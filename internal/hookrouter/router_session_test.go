package hookrouter

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
)

type fakeLedger struct {
	denied   map[string]bool // hash
	focus    map[string]int  // path key -> line
	narrowed map[string]bool // hash
	wdenied  map[string]bool // hash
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

// TOK F2: what a Grep answered by the guard would have printed depends on
// what it asked for. Claude Code's Grep prints the matching files unless
// output_mode is "content", so the saving kept in the ledger is measured
// against a path per site there, and against a line per site only for a
// search that asked for lines.
func TestGrepGuardRawIsWhatTheSearchWouldHavePrinted(t *testing.T) {
	sym := hookindex.Symbol{Name: "ChargeCard", Kind: "function", Path: "billing/charge.go", Start: 4, End: 9, TotalCallers: 9}
	grepIn := func(mode string) Input {
		in := Input{SessionID: "s1", ToolName: "Grep", ToolInput: map[string]any{"pattern": "ChargeCard"}}
		if mode != "" {
			in.ToolInput["output_mode"] = mode
		}
		return in
	}
	sites := int64(1 + sym.TotalCallers)
	path := int64(len(sym.Path))
	for mode, want := range map[string]int64{
		"":                   sites * (path + 1),
		"files_with_matches": sites * (path + 1),
		"content":            sites * (path + 80),
	} {
		r := router(t, &fakeIndex{syms: map[string][]hookindex.Symbol{"ChargeCard": {sym}}}, Rules{})
		out, row, record := r.Dispatch(context.Background(), grepIn(mode))
		if out == nil || out.Hook.Decision != "deny" || !record || row.Route != hookledger.RouteGrep {
			t.Fatalf("%q: not answered: %+v %+v", mode, out, row)
		}
		if row.Raw != want {
			t.Errorf("output_mode %q: raw %d, want %d", mode, row.Raw, want)
		}
	}
}

// TOK F2: the text search the guard's answer names, and the same search
// narrowed so the guard lets it by, are kept under the name's hash, so the
// ledger shows that the search ran after the answer.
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
