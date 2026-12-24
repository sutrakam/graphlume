package discover

import (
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
	if g.TotalSaved != 34000/4 || g.TotalShown != 6000 || g.ReadBack.Saved != -500 || g.ByDay[0].Saved != 34000/4 {
		t.Errorf("total: %+v", g)
	}
	if g.Symbols.Events != 2 || g.Symbols.Raw != 8000 || g.Symbols.Compressed != 1600 || g.Symbols.Saved != 1600 {
		t.Errorf("read_symbol: %+v", g.Symbols)
	}
}
