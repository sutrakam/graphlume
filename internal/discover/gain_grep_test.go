package discover

import (
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// TOK F2: the Grep guard's line is what the ledger shows happened. A search
// the guard answered and the session then ran as text after all saved
// nothing: the session got the answer and the search's output. Only an answer
// that stood in for its search is an event with a saving.
func TestGrepSavingCountsOnlyAnswersThatReplacedTheSearch(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	name, other := hookledger.Hash("ChargeCard"), hookledger.Hash("Refund")
	guard := func(sess string, at int, hash string, raw, shown int64) hookledger.Row {
		return hookledger.Row{Session: sess, Time: t0.Add(time.Duration(at) * time.Second), Tool: "Grep", Hash: hash, Route: hookledger.RouteGrep, Raw: raw, Compressed: shown}
	}
	pass := func(sess string, at int, tool, hash string) hookledger.Row {
		return hookledger.Row{Session: sess, Time: t0.Add(time.Duration(at) * time.Second), Tool: tool, Hash: hash, Route: hookledger.RoutePassthrough}
	}
	rows := []hookledger.Row{
		// s1 was answered twice for ChargeCard, then ran the search as text.
		guard("s1", 0, name, 900, 700),
		guard("s1", 1, name, 900, 700),
		pass("s1", 2, "Grep", name),
		// s1's answer for Refund stood: nothing searched it afterwards.
		guard("s1", 3, other, 2000, 400),
		// s2 ran the search BEFORE the answer, and s3 is another session.
		pass("s2", 0, "Grep", name),
		guard("s2", 1, name, 1200, 400),
		pass("s3", 9, "Grep", name),
		// A Read or a command under the same hash is not that search.
		pass("s2", 5, "Bash", name),
		// With no session nothing links two calls.
		guard("", 0, name, 800, 400),
		pass("", 1, "Grep", name),
	}
	g := Sum(rows, 7, t0.Add(-time.Hour))
	// Stood: s1/Refund 2000-400, s2 1200-400, sessionless 800-400. Not: the
	// two s1/ChargeCard answers, 1400 bytes shown and nothing kept out.
	want := Line{Events: 3, Raw: 4000, Compressed: 1200 + 1400, Saved: (4000 - 2600) / 4, SearchedAnyway: 2, Basis: g.Grep.Basis}
	if g.Grep != want {
		t.Fatalf("grep guard = %+v\nwant         %+v", g.Grep, want)
	}
	if g.TotalRaw != 4000 || g.TotalShown != 2600 || g.TotalSaved != 350 {
		t.Errorf("total raw %d shown %d saved %d", g.TotalRaw, g.TotalShown, g.TotalSaved)
	}
	if len(g.ByDay) != 1 || g.ByDay[0].Events != 3 || g.ByDay[0].Saved != 350 {
		t.Errorf("by day = %+v", g.ByDay)
	}
	if g.Decisions != int64(len(rows)) || g.Passed != 5 {
		t.Errorf("decisions %d passed %d", g.Decisions, g.Passed)
	}
}

// A session whose every answer was followed by the search reports a cost, not
// a saving, and no event.
func TestGrepAnswerFollowedByItsSearchIsACost(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	h := hookledger.Hash("ChargeCard")
	g := Sum([]hookledger.Row{
		{Session: "s", Time: t0, Tool: "Grep", Hash: h, Route: hookledger.RouteGrep, Raw: 870, Compressed: 717},
		{Session: "s", Time: t0.Add(time.Second), Tool: "Grep", Hash: h, Route: hookledger.RoutePassthrough},
	}, 7, t0.Add(-time.Hour))
	if g.Grep.Events != 0 || g.Grep.SearchedAnyway != 1 || g.Grep.Raw != 0 || g.Grep.Compressed != 717 || g.Grep.Saved != -179 || g.TotalSaved != -179 {
		t.Fatalf("grep guard = %+v, total saved %d", g.Grep, g.TotalSaved)
	}
}

// TOK F5: the Grep guard no longer denies, so its rows keep nothing out
// (Raw 0) and the line is the context it added, as a cost: never a saving.
func TestGrepAnswerAddedToASearchIsACostNotASaving(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	rows := []hookledger.Row{
		{Session: "s", Time: t0, Tool: "Grep", Hash: hookledger.Hash("ChargeCard"), Route: hookledger.RouteGrep, Compressed: 900},
		{Session: "s", Time: t0.Add(time.Second), Tool: "Grep", Hash: hookledger.Hash("RefundCard"), Route: hookledger.RouteGrep, Compressed: 700},
	}
	g := Sum(rows, 7, t0.Add(-time.Hour))
	if g.Grep.Raw != 0 || g.Grep.Compressed != 1600 || g.Grep.Saved != -400 || g.TotalSaved != -400 {
		t.Fatalf("grep = %+v, total saved %d: want nothing kept out and 1,600 bytes shown", g.Grep, g.TotalSaved)
	}
}
