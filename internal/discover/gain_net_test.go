package discover

import (
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// A 40 KB file answered with a 2 KB outline, then read in a 6 KB range by the
// same session: the guard kept 32 KB out of the context, not 38 KB.
func TestReadSavingIsNetOfFollowUpReads(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	h := hookledger.Hash("/r/big.go")
	rows := []hookledger.Row{{Session: "s", Time: t0, Tool: "Read", Hash: h, Route: hookledger.RouteRead, Raw: 40000, Compressed: 2000}}
	reads := []hookledger.ReadRow{
		{Session: "s", Time: t0.Add(time.Second), Hash: h, Bytes: 6000, Ranged: true},
		{Session: "other", Time: t0.Add(time.Second), Hash: h, Bytes: 9999}, // another session: not subtracted
		{Session: "s", Time: t0.Add(-time.Second), Hash: h, Bytes: 7777},    // before the outline: not subtracted
	}
	g := SumNet(rows, reads, 7, t0.Add(-time.Hour))
	if g.Read.FollowUp != 6000 || g.Read.Saved != 8000 || g.TotalSaved != 8000 {
		t.Fatalf("read = %+v, total saved %d", g.Read, g.TotalSaved)
	}
	if len(g.ByDay) != 1 || g.ByDay[0].Saved != 8000 {
		t.Fatalf("by day = %+v", g.ByDay)
	}
	if g.Read.Basis == Sum(rows, 7, t0).Read.Basis {
		t.Fatal("the basis still says upper bound")
	}
}

// A file read again after an edit is new text, and no cost of the outline.
func TestReadsAfterAnEditAreNotFollowUps(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	h, before, after := hookledger.Hash("/r/big.go"), hookledger.Hash("before"), hookledger.Hash("after")
	guard := hookledger.Row{Session: "s", Time: at(0), Tool: "Read", Hash: h, Route: hookledger.RouteRead, Raw: 40000, Compressed: 2000}
	reads := []hookledger.ReadRow{
		{Session: "s", Time: at(0), Hash: h, Ranged: true, Rewritten: true},
		{Session: "s", Time: at(0), Hash: h, Bytes: 900, Ranged: true, FileHash: before},
		{Session: "s", Time: at(1), Hash: h, Bytes: 6000, Ranged: true, FileHash: before}, // a follow-up
		{Session: "s", Time: at(3), Hash: h, Bytes: 30000, FileHash: after},
		{Session: "s", Time: at(4), Hash: h, Bytes: 5000, Ranged: true, FileHash: after},
	}
	if g := SumNet([]hookledger.Row{guard}, reads, 7, t0.Add(-time.Hour)); g.Read.FollowUp != 6000 || g.Read.Saved != 8000 {
		t.Errorf("%+v", g.Read)
	}
	// Answered again for the new text, its Reads count from there.
	again := guard
	again.Time = at(5)
	more := append(reads[:len(reads):len(reads)],
		hookledger.ReadRow{Session: "s", Time: at(5), Hash: h, Ranged: true, Rewritten: true},
		hookledger.ReadRow{Session: "s", Time: at(5), Hash: h, Bytes: 900, Ranged: true, FileHash: after},
		hookledger.ReadRow{Session: "s", Time: at(6), Hash: h, Bytes: 1000, Ranged: true, FileHash: after})
	if g := SumNet([]hookledger.Row{guard, again}, more, 7, t0.Add(-time.Hour)); g.Read.FollowUp != 7000 {
		t.Errorf("%+v", g.Read)
	}
	// What is not known to have changed counts, as it always did.
	for i := range reads {
		reads[i].FileHash = ""
	}
	if g := SumNet([]hookledger.Row{guard}, reads, 7, t0.Add(-time.Hour)); g.Read.FollowUp != 40000 {
		t.Errorf("%+v", g.Read)
	}
}

// Without read rows (a ledger from before the recorder) nothing changes.
func TestSumNetWithoutReadsIsSum(t *testing.T) {
	rows := []hookledger.Row{{Session: "s", Time: time.Unix(1, 0), Tool: "Read", Hash: "h", Route: hookledger.RouteRead, Raw: 400, Compressed: 20}}
	if a, b := SumNet(rows, nil, 7, time.Unix(0, 0)), Sum(rows, 7, time.Unix(0, 0)); a.Read != b.Read || a.TotalSaved != b.TotalSaved {
		t.Fatalf("%+v vs %+v", a.Read, b.Read)
	}
}

// TOK F6, as a ledger: whatever the rows say, the Read guard's reported saving
// for a file is never more than a Read can return, and never less than the
// outline shown.
//
//   - a row from before the router bounded it holds the whole of a 4 MB file;
//   - the Read the hook narrowed is recorded when it runs, and is not a
//     follow-up (its lines were never in the row);
//   - reading one part five times subtracts no more than the guard kept out.
func TestReadSavingIsBoundedByWhatTheReadWouldReturn(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	huge, twice, loop := hookledger.Hash("/r/huge.go"), hookledger.Hash("/r/twice.go"), hookledger.Hash("/r/loop.go")
	rows := []hookledger.Row{
		{Session: "s", Time: at(0), Tool: "Read", Hash: huge, Route: hookledger.RouteRead, Raw: 4 << 20, Compressed: 3000},
		{Session: "s", Time: at(10), Tool: "Read", Hash: twice, Route: hookledger.RouteRead, Raw: 36000, Compressed: 2000},
		{Session: "s", Time: at(20), Tool: "Read", Hash: loop, Route: hookledger.RouteRead, Raw: 20000, Compressed: 1000},
	}
	reads := []hookledger.ReadRow{
		// twice.go: the narrowing, the narrowed Read as it ran, one real follow-up.
		{Session: "s", Time: at(10), Hash: twice, Ranged: true, Rewritten: true},
		{Session: "s", Time: at(10), Hash: twice, Bytes: 1500, Ranged: true},
		{Session: "s", Time: at(11), Hash: twice, Bytes: 5000, Ranged: true},
		// loop.go: the narrowed Read, then the same 9 KB five times.
		{Session: "s", Time: at(20), Hash: loop, Ranged: true, Rewritten: true},
		{Session: "s", Time: at(20), Hash: loop, Bytes: 800, Ranged: true},
		{Session: "s", Time: at(21), Hash: loop, Bytes: 9000, Ranged: true},
		{Session: "s", Time: at(22), Hash: loop, Bytes: 9000, Ranged: true},
		{Session: "s", Time: at(23), Hash: loop, Bytes: 9000, Ranged: true},
		{Session: "s", Time: at(24), Hash: loop, Bytes: 9000, Ranged: true},
		{Session: "s", Time: at(25), Hash: loop, Bytes: 9000, Ranged: true},
	}
	const (
		wantRaw      = hookledger.ReadMaxBytes + 36000 + 20000
		wantFollowUp = 5000 + 20000 // twice.go's one follow-up; loop.go's, up to what was kept out
		outlines     = 3000 + 2000 + 1000
	)
	for name, g := range map[string]Gain{"upper bound": Sum(rows, 7, t0.Add(-time.Hour)), "net": SumNet(rows, reads, 7, t0.Add(-time.Hour))} {
		if g.Read.Raw != wantRaw {
			t.Errorf("%s: raw %d, want %d: a Read returns at most %d bytes", name, g.Read.Raw, wantRaw, hookledger.ReadMaxBytes)
		}
		if most := int64(len(rows)) * hookledger.ReadMaxBytes / 4; g.Read.Saved > most {
			t.Errorf("%s: %d tokens saved by %d Reads, which can return %d at most", name, g.Read.Saved, len(rows), most)
		}
		if g.Read.Saved < -outlines/4 {
			t.Errorf("%s: %d tokens saved, less than the outlines cost (%d)", name, g.Read.Saved, -outlines/4)
		}
	}
	g := SumNet(rows, reads, 7, t0.Add(-time.Hour))
	if g.Read.FollowUp != wantFollowUp {
		t.Errorf("follow-up %d, want %d", g.Read.FollowUp, wantFollowUp)
	}
	if want := int64(wantRaw-outlines-wantFollowUp) / 4; g.Read.Saved != want || g.TotalSaved != want {
		t.Errorf("saved %d (total %d), want %d", g.Read.Saved, g.TotalSaved, want)
	}
	if len(g.ByDay) != 1 || g.ByDay[0].Saved > g.Read.Saved+3 || g.ByDay[0].Saved < g.Read.Saved-3 {
		t.Errorf("by day %+v does not add up to %d", g.ByDay, g.Read.Saved)
	}
}
