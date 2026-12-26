package discover

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// addsUp checks that the days and the sources each hold the whole of the total.
func addsUp(t *testing.T, name string, g Gain) {
	t.Helper()
	var days int64
	for i, d := range g.ByDay {
		days += d.Saved
		if i > 0 && g.ByDay[i-1].Date >= d.Date {
			t.Errorf("%s: days out of order: %+v", name, g.ByDay)
		}
	}
	if days != g.TotalSaved {
		t.Errorf("%s: the days add up to %d, the total is %d: %+v", name, days, g.TotalSaved, g.ByDay)
	}
	var bytes, tokens int64
	sources := []Line{g.Wrap, g.Read, g.Grep, g.ReadBack, g.Repeats}
	for _, l := range sources {
		bytes += l.Raw - l.Compressed - l.FollowUp
		tokens += l.Saved
	}
	// Each source's tokens are rounded from its own bytes.
	if off := tokens - g.TotalSaved; bytes != g.TotalRaw-g.TotalShown || off < -int64(len(sources)) || off > int64(len(sources)) {
		t.Errorf("%s: the sources add up to %d bytes and %d tokens, the total is %d and %d", name, bytes, tokens, g.TotalRaw-g.TotalShown, g.TotalSaved)
	}
}

// What a read of kept output cost is on its day, though the day has no call.
func TestADayThatOnlyReadBackIsCounted(t *testing.T) {
	d1, code := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local), 0
	rows := []hookledger.Row{{Time: d1, Tool: "Bash", Route: hookledger.RouteWrap, Raw: 20000, Compressed: 4000, ExitCode: &code}}
	events := []hookledger.Event{{Time: d1.AddDate(0, 0, 1), Source: hookledger.SourceSandboxQuery, Shown: 8000}}
	g := Sum(rows, 7, d1)
	g.AddEvents(events)
	addsUp(t, "read back", g)
	if len(g.ByDay) != 2 || g.ByDay[1].Date != "2026-12-03" || g.ByDay[1].Saved != -2000 {
		t.Errorf("%+v", g.ByDay)
	}
	// A caller that listed the day itself does not have the cost twice.
	listed := Sum(rows, 7, d1)
	listed.ByDay = append(listed.ByDay, Day{Date: "2026-12-03"})
	listed.AddEvents(events)
	if fmt.Sprint(listed) != fmt.Sprint(g) {
		t.Errorf("%+v, want %+v", listed, g)
	}
}

// So is what a session read, after midnight, of a file answered for before it.
func TestADayThatOnlyFollowedUpIsCounted(t *testing.T) {
	d1, h := time.Date(2026, 12, 2, 23, 0, 0, 0, time.Local), hookledger.Hash("/r/big.go")
	g := SumNet([]hookledger.Row{{Session: "s", Time: d1, Tool: "Read", Hash: h, Route: hookledger.RouteRead, Raw: 40000, Compressed: 2000}},
		[]hookledger.ReadRow{{Session: "s", Time: d1.Add(2 * time.Hour), Hash: h, Bytes: 6000, Ranged: true}}, 7, d1)
	addsUp(t, "follow-up", g)
	if len(g.ByDay) != 2 || g.ByDay[1].Date != "2026-12-03" || g.ByDay[1].Saved != -1500 {
		t.Errorf("%+v", g.ByDay)
	}
}

// One command that was both shortened and had repeated lines left out is one
// call of its day.
func TestAWrappedRepeatIsOneCallOfItsDay(t *testing.T) {
	now, code := time.Now(), 0
	g := Sum([]hookledger.Row{{Time: now, Tool: "Bash", Route: hookledger.RouteWrap, Raw: 9000, Compressed: 4000, ExitCode: &code}}, 7, now)
	g.AddEvents([]hookledger.Event{
		{Time: now, Source: hookledger.SourceRepeat, Raw: 4000, Shown: 400, Wrapped: true},
		{Time: now, Source: hookledger.SourceRepeat, Raw: 5000, Shown: 500},
	})
	addsUp(t, "wrapped repeat", g)
	if g.ByDay[0].Events != 2 || g.Wrap.Events != 1 || g.Repeats.Events != 2 {
		t.Errorf("%+v", g)
	}
}

// Whatever the ledger holds, on whatever days, the days, the sources and the
// total are one figure.
func TestDaysAndSourcesAddUpToTheTotal(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	for n := range 300 {
		at := func() time.Time { return t0.Add(time.Duration(r.IntN(7*24*60)) * time.Minute) }
		pick := func(of ...string) string { return of[r.IntN(len(of))] }
		size := func(most int64) int64 { return r.Int64N(most) }
		var rows []hookledger.Row
		var reads []hookledger.ReadRow
		var events []hookledger.Event
		for range r.IntN(8) {
			row := hookledger.Row{Session: pick("a", "b"), Time: at(), Hash: pick("f", "g"), Raw: size(300000), Compressed: size(40000)}
			switch r.IntN(4) {
			case 0:
				code := r.IntN(2)
				row.Tool, row.Route, row.ExitCode = "Bash", hookledger.RouteWrap, &code
			case 1:
				row.Tool, row.Route = "Read", hookledger.RouteRead
			case 2:
				row.Tool, row.Route = "Grep", hookledger.RouteGrep
			default:
				row.Tool, row.Route = "Grep", hookledger.RoutePassthrough
			}
			rows = append(rows, row)
		}
		for range r.IntN(8) {
			reads = append(reads, hookledger.ReadRow{Session: pick("a", "b"), Time: at(), Hash: pick("f", "g"), Bytes: size(50000),
				Ranged: r.IntN(2) == 0, Rewritten: r.IntN(4) == 0, FileHash: pick("", "x", "y")})
		}
		for range r.IntN(8) {
			events = append(events, hookledger.Event{Time: at(), Source: pick(hookledger.SourceSandboxQuery, hookledger.SourceRepeat, hookledger.SourceReadSymbol),
				PathKey: pick("", "p"), Raw: size(30000), Shown: size(30000), Wrapped: r.IntN(2) == 0})
		}
		g := SumNet(rows, reads, 7, t0)
		addsUp(t, fmt.Sprintf("ledger %d", n), g)
		g.AddEvents(events)
		addsUp(t, fmt.Sprintf("ledger %d with events", n), g)
		if t.Failed() {
			return
		}
	}
}
