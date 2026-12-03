package discover

import (
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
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

// Without read rows (a ledger from before the recorder) nothing changes.
func TestSumNetWithoutReadsIsSum(t *testing.T) {
	rows := []hookledger.Row{{Session: "s", Time: time.Unix(1, 0), Tool: "Read", Hash: "h", Route: hookledger.RouteRead, Raw: 400, Compressed: 20}}
	if a, b := SumNet(rows, nil, 7, time.Unix(0, 0)), Sum(rows, 7, time.Unix(0, 0)); a.Read != b.Read || a.TotalSaved != b.TotalSaved {
		t.Fatalf("%+v vs %+v", a.Read, b.Read)
	}
}
