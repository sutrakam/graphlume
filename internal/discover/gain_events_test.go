package discover

import (
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// TestAddEvents: a kept log read back comes off the total; definitions of one
// file are set against that file once, and are not in the total.
func TestAddEvents(t *testing.T) {
	now, code := time.Now(), 0
	g := Sum([]hookledger.Row{{Time: now, Tool: "Bash", Route: hookledger.RouteWrap, Raw: 40000, Compressed: 4000, ExitCode: &code}}, 7, now.Add(-time.Hour))
	file := hookledger.PathKey("a.go")
	g.AddEvents([]hookledger.Event{
		{Time: now, Source: hookledger.SourceSandboxQuery, Shown: 2000},
		{Time: now, Source: hookledger.SourceReadSymbol, PathKey: file, Raw: 8000, Shown: 400},
		{Time: now, Source: hookledger.SourceReadSymbol, PathKey: file, Raw: 8000, Shown: 400},
		{Time: now, Source: hookledger.SourceReadSymbol, Shown: 800}, // the rest of a cut answer
	})
	const want = (hookledger.WrapMaxBytes - 4000 - 2000) / 4
	if g.TotalSaved != want || g.TotalShown != 6000 || g.ReadBack.Saved != -500 || g.ByDay[0].Saved != want {
		t.Errorf("total: %+v", g)
	}
	if g.Symbols.Events != 2 || g.Symbols.Raw != 8000 || g.Symbols.Compressed != 1600 || g.Symbols.Saved != 1600 {
		t.Errorf("read_symbol: %+v", g.Symbols)
	}
}

// A wrapped command's output that the agent already had is one output: what
// it printed is counted once, and what the agent saw is what it saw.
func TestARepeatOfWrappedOutputIsCountedOnce(t *testing.T) {
	now, code := time.Now(), 0
	wrap := hookledger.Row{Time: now, Tool: "Bash", Route: hookledger.RouteWrap, Raw: 3840, Compressed: 3840, ExitCode: &code}
	total := func(rows int, events ...hookledger.Event) Gain {
		var rs []hookledger.Row
		for range rows {
			rs = append(rs, wrap)
		}
		g := Sum(rs, 7, now.Add(-time.Hour))
		g.AddEvents(events)
		return g
	}
	left := hookledger.Event{Time: now, Source: hookledger.SourceRepeat, Raw: 3840, Shown: 239, Wrapped: true}
	if g := total(2, left); g.TotalRaw != 7680 || g.TotalShown != 4079 || g.TotalSaved != 900 || g.Repeats.Raw != 3840 || g.ByDay[0].Saved != 900 {
		t.Errorf("printed 7680 and seen 4079: %+v", g)
	}
	// Run once more for the whole of it, which only the note made happen.
	if g := total(3, left, hookledger.Event{Time: now, Source: hookledger.SourceRepeat, Shown: 3840, Wrapped: true}); g.TotalRaw != 7680 ||
		g.TotalShown != 7919 || g.TotalSaved != -59 {
		t.Errorf("seen 3840, 239 and 3840 in place of 7680: %+v", g)
	}
	// Output that was not wrapped has no other row.
	left.Wrapped = false
	if g := total(0, left); g.TotalRaw != 3840 || g.TotalShown != 239 {
		t.Errorf("%+v", g)
	}
}

// Of a long output the client shows no more than a part, wrapped or not.
func TestWrapSavingIsBoundedByWhatTheClientShows(t *testing.T) {
	now, code := time.Now(), 0
	row := func(raw, shown int64) hookledger.Row {
		return hookledger.Row{Time: now, Tool: "Bash", Route: hookledger.RouteWrap, Raw: raw, Compressed: shown, ExitCode: &code}
	}
	g := Sum([]hookledger.Row{row(3_402_644, 4800)}, 7, now.Add(-time.Hour))
	if g.Wrap.Raw != hookledger.WrapMaxBytes || g.Wrap.Saved != (hookledger.WrapMaxBytes-4800)/4 || g.ByDay[0].Saved != g.Wrap.Saved ||
		!strings.Contains(g.Wrap.Basis, "30,000 bytes") {
		t.Errorf("%+v", g.Wrap)
	}
	if g := Sum([]hookledger.Row{row(50000, 40000)}, 7, now); g.Wrap.Saved != 0 {
		t.Errorf("both are cut at one place: %+v", g.Wrap)
	}
}
