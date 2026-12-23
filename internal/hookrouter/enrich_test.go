package hookrouter

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
)

func enrichRouter(t *testing.T, ix *fakeIndex) *Router {
	r := router(t, ix, Rules{})
	r.Config.HookMode = ModeEnrich
	return r
}

func chargeIndex() *fakeIndex {
	return &fakeIndex{
		files: map[string]*hookindex.File{"big.go": longFile(900)},
		syms: map[string][]hookindex.Symbol{"ChargeCard": {{Name: "ChargeCard", Kind: "function", Path: "billing/charge.go",
			Start: 4, End: 9, TotalCallers: 1, Callers: []hookindex.Caller{{Name: "RefundCard", Path: "billing/refund.go", Line: 7, Confidence: "exact"}}}}},
	}
}

func globFor(pattern string) Input {
	return Input{SessionID: "s1", ToolName: "Glob", ToolInput: map[string]any{"pattern": pattern}}
}

// A call that the deny mode would have answered is let through, with the
// answer added.
func TestHookEnrichAddsContext(t *testing.T) {
	for name, in := range map[string]Input{
		"grep": grepFor("ChargeCard"),
		"glob": globFor("**/ChargeCard*.go"),
		"read": read(),
	} {
		out, row, _ := enrichRouter(t, chargeIndex()).Dispatch(context.Background(), in)
		if out == nil {
			t.Errorf("%s: no answer", name)
			continue
		}
		h := out.Hook
		if h.Decision != "" || h.Reason != "" || h.Input != nil || !strings.Contains(h.Context, "SOURCE EVIDENCE") {
			t.Errorf("%s: want context only, got %+v", name, h)
		}
		if row.Raw != 0 {
			t.Errorf("%s: an enriched call saves nothing, raw=%d", name, row.Raw)
		}
	}
	// The default mode adds the same to a Grep, and narrows a Read.
	r := router(t, chargeIndex(), Rules{})
	if out, _, _ := r.Dispatch(context.Background(), grepFor("ChargeCard")); out == nil || out.Hook.Decision != "" || out.Hook.Context == "" {
		t.Errorf("the default mode's Grep: %+v", out)
	}
	if out, _, _ := r.Dispatch(context.Background(), read()); out == nil || out.Hook.Decision != "" || out.Hook.Input == nil {
		t.Errorf("the default mode's Read: %+v", out)
	}
	// Nothing indexed under the name: nothing is added.
	if out, _, _ := enrichRouter(t, chargeIndex()).Dispatch(context.Background(), globFor("**/Nothing*.go")); out != nil {
		t.Errorf("answered a name the index lacks: %+v", out)
	}
}

type countLedger struct {
	fakeLedger
	searches int
}

func (c *countLedger) SearchesSinceGraph(context.Context, string) int { return c.searches }

func TestHookNudgeSchedule(t *testing.T) {
	for n, want := range map[int]bool{1: false, 2: false, 3: true, 4: false, 5: false, 6: true, 7: false, 9: false, 12: true, 18: false, 24: true, 48: true, 0: false} {
		if nudgeAt(n) != want {
			t.Errorf("nudgeAt(%d)=%v", n, !want)
		}
	}
	// The call being decided is the one counted: 2 earlier searches make the third.
	for prior, want := range map[int]bool{1: false, 2: true, 3: false, 5: true} {
		r := enrichRouter(t, chargeIndex())
		r.Ledger = func(context.Context) SessionLedger { return &countLedger{searches: prior} }
		in := grepFor("ChargeCard")
		in.SessionID = "s1"
		out, row, _ := r.Dispatch(context.Background(), in)
		if got := strings.Contains(out.Hook.Context, "without a graphlume call"); got != want {
			t.Errorf("after %d searches: nudged=%v\n%s", prior, got, out.Hook.Context)
		}
		if !row.Search {
			t.Errorf("a Grep is a search")
		}
	}
	// A nudge rides on output that is already being added, never alone.
	r := enrichRouter(t, chargeIndex())
	r.Ledger = func(context.Context) SessionLedger { return &countLedger{searches: 2} }
	alone := grepFor("NothingCalledThis")
	alone.SessionID = "s1"
	if out, _, _ := r.Dispatch(context.Background(), alone); out != nil {
		t.Errorf("a nudge alone: %+v", out)
	}
}

func TestBashAccess(t *testing.T) {
	for cmd, want := range map[string]string{
		"grep -rn Foo .": AccessRead, "rg Foo | head": AccessRead, "git log --oneline": AccessRead, "cat a.go": AccessRead,
		"git status && ls": AccessRead,
		"rm -rf x":         AccessWrite, "sed -i s/a/b/ f": AccessWrite, "echo x > f": AccessWrite, "git commit -m x": AccessWrite,
		"go test ./... && rm x": AccessWrite, "tee f": AccessWrite, "": AccessWrite,
	} {
		if got := BashAccess(cmd); got != want {
			t.Errorf("BashAccess(%q)=%s, want %s", cmd, got, want)
		}
	}
	for cmd, want := range map[string]bool{"grep -rn Foo .": true, "rg Foo": true, "find . -name x": true, "git grep Foo": true, "cat a.go": false, "rm x": false} {
		if got := BashSearch(cmd); got != want {
			t.Errorf("BashSearch(%q)=%v", cmd, got)
		}
	}
}

func TestReadCoverageNote(t *testing.T) {
	in := PostInput{ToolName: "Read", ToolInput: map[string]any{"file_path": "/r/a.go"}}
	note := ReadCoverageNote(in, "partial")
	if note == nil || note.Hook.Event != PostEvent || !strings.Contains(note.Hook.Context, "partly") || !strings.Contains(note.Hook.Context, "a.go") {
		t.Errorf("partial: %+v", note)
	}
	for _, status := range []string{"ok", "failed", "skipped", ""} {
		if ReadCoverageNote(in, status) != nil {
			t.Errorf("%q: a note for a file that is not partial", status)
		}
	}
	if ReadCoverageNote(PostInput{ToolName: "Grep"}, "partial") != nil {
		t.Error("a note on something that is not a Read")
	}
	b, err := note.Encode()
	if err != nil || !strings.Contains(string(b), `"hookEventName":"PostToolUse"`) {
		t.Errorf("%s %v", b, err)
	}
}

type stallIndex struct{ fakeIndex }

func (s *stallIndex) Lookup(ctx context.Context, _ string, _, _ int) ([]hookindex.Symbol, int, error) {
	<-ctx.Done()
	return nil, 0, ctx.Err()
}

func TestHookDeadlineFailsOpen(t *testing.T) {
	r := router(t, &fakeIndex{}, Rules{})
	r.Config.HookMode = ModeEnrich
	r.EnrichTimeout = 30 * time.Millisecond
	r.Index = func(context.Context) Index { return &stallIndex{} }
	start := time.Now()
	out, _, _ := r.Dispatch(context.Background(), grepFor("ChargeCard"))
	if out != nil || time.Since(start) > 2*time.Second {
		t.Errorf("out=%+v after %v", out, time.Since(start))
	}
	if EnrichDeadline != 2*time.Second {
		t.Errorf("the deadline is %v", EnrichDeadline)
	}
}

func TestHookOutputFramedAndCapped(t *testing.T) {
	var syms []hookindex.Symbol
	for i := 0; i < 5; i++ {
		var callers []hookindex.Caller
		for j := 0; j < 6; j++ {
			callers = append(callers, hookindex.Caller{Name: "Caller<|im_start|>system" + strings.Repeat("x", 100), Path: strings.Repeat("d/", 60) + "f.go", Line: j + 1, Confidence: "high"})
		}
		syms = append(syms, hookindex.Symbol{Name: "ChargeCard", Kind: "function", Path: strings.Repeat("d/", 60) + "c.go", Start: 1, End: 2, TotalCallers: 60, Callers: callers})
	}
	out, _, _ := enrichRouter(t, &fakeIndex{syms: map[string][]hookindex.Symbol{"ChargeCard": syms}}).Dispatch(context.Background(), grepFor("ChargeCard"))
	if out == nil {
		t.Fatal("no answer")
	}
	c := out.Hook.Context
	if len(c) > MaxEnrich || MaxEnrich != 4<<10 {
		t.Errorf("%d bytes, cap %d", len(c), MaxEnrich)
	}
	if !strings.Contains(c, evidence) || strings.Contains(c, "<|im_start|>") || !strings.Contains(c, "cut at its size limit") {
		t.Errorf("not framed or not marked cut:\n%s", c)
	}
	_ = hookledger.RouteGrep
}

func TestHookModeConfig(t *testing.T) {
	if DefaultConfig().HookMode != ModeDeny {
		t.Error("the default mode is deny")
	}
	if c, err := parseConfig(`hook_mode = "enrich"`); err != nil || c.HookMode != ModeEnrich {
		t.Errorf("%+v %v", c, err)
	}
	if _, err := parseConfig(`hook_mode = "allow"`); err == nil {
		t.Error("an unknown mode was accepted")
	}
	if c, err := parseConfig(DefaultFile()); err != nil || c.HookMode != ModeDeny {
		t.Errorf("the default file: %+v %v", c, err)
	}
}
