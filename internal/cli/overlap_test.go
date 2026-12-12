package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/report"
)

func overlapFixture(name string) string { return filepath.Join("testdata", "overlap", name) }

// overlapOf compares this.json with the named fixtures, each labelled by its
// own name.
func overlapOf(t *testing.T, names ...string) report.OverlapReport {
	t.Helper()
	var others []overlapInput
	for _, n := range names {
		others = append(others, overlapInput{label: n, path: overlapFixture(n)})
	}
	rep, err := computeOverlapFiles(overlapFixture("this.json"), others)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// TestOverlapFindsTheSameSymbolAndDirectNeighbours: a symbol both pull
// requests change; another pull request changing a direct caller (the edge
// is in this pull request's evidence) or a direct callee (the edge is in the
// other's), at high or exact only.
func TestOverlapFindsTheSameSymbolAndDirectNeighbours(t *testing.T) {
	parallelTest(t)
	rep := overlapOf(t, "same.json", "caller.json", "callee.json")
	if rep.Compared != 3 || len(rep.Skipped) != 0 {
		t.Fatalf("compared %d, skipped %+v", rep.Compared, rep.Skipped)
	}
	type row struct{ other, kind, ours, theirs, conf string }
	var got []row
	for _, o := range rep.Overlaps {
		got = append(got, row{o.Other, o.Kind, o.Ours.Symbol, o.Theirs.Symbol, o.Confidence})
	}
	want := []row{
		{"same.json", report.OverlapSameSymbol, "ChargeCard", "ChargeCard", ""},
		{"caller.json", report.OverlapChangesCaller, "ChargeCard", "Checkout", "exact"},
		{"callee.json", report.OverlapChangesCallee, "Refund", "Tax", "high"},
	}
	if len(got) != len(want) {
		t.Fatalf("overlaps = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("overlap %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if rep.Overlaps[0].Ours.File != "pay/charge.go" || rep.Overlaps[0].Ours.Line != 10 {
		t.Errorf("same_symbol is not located: %+v", rep.Overlaps[0].Ours)
	}
}

// TestOverlapIgnoresLowAndMediumEdges: a medium or low edge between two
// changed symbols is not an overlap, and a pull request with nothing in
// common gives none.
func TestOverlapIgnoresLowAndMediumEdges(t *testing.T) {
	parallelTest(t)
	rep := overlapOf(t, "low.json", "none.json")
	if rep.Compared != 2 {
		t.Fatalf("compared %d, want 2 (skipped %+v)", rep.Compared, rep.Skipped)
	}
	if len(rep.Overlaps) != 0 {
		t.Fatalf("overlaps from low/medium edges or unrelated changes: %+v", rep.Overlaps)
	}
}

// TestOverlapSkipsEvidenceItCannotRead: another schema, another command,
// evidence made before changed symbols were recorded, and a missing file are
// each skipped with a reason; the comparison goes on.
func TestOverlapSkipsEvidenceItCannotRead(t *testing.T) {
	parallelTest(t)
	rep := overlapOf(t, "v2.json", "verify.json", "old.json", "missing.json", "same.json")
	if rep.Compared != 1 || len(rep.Overlaps) != 1 {
		t.Fatalf("compared %d, overlaps %+v", rep.Compared, rep.Overlaps)
	}
	reasons := map[string]string{}
	for _, s := range rep.Skipped {
		reasons[s.Other] = s.Reason
	}
	for name, want := range map[string]string{
		"v2.json":      "graphlume.evidence/v2",
		"verify.json":  "pr-impact",
		"old.json":     "changed",
		"missing.json": "read",
	} {
		if !strings.Contains(reasons[name], want) {
			t.Errorf("%s: reason %q, want one naming %q", name, reasons[name], want)
		}
	}
	// This pull request's own evidence must be readable: that is an error.
	if _, err := computeOverlapFiles(overlapFixture("v2.json"), nil); err == nil {
		t.Error("an unreadable evidence file for this pull request was accepted")
	}
}

// TestOverlapCommandTextAndJSON: the text form is one line per other pull
// request and nothing when nothing overlaps; --json carries the stable
// fields; labels come from LABEL=PATH.
func TestOverlapCommandTextAndJSON(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	this := overlapFixture("this.json")
	same, _ := filepath.Abs(overlapFixture("same.json"))
	callee, _ := filepath.Abs(overlapFixture("callee.json"))
	v2, _ := filepath.Abs(overlapFixture("v2.json"))
	thisAbs, _ := filepath.Abs(this)

	out, errOut, err := runSplit(t, root, "overlap", thisAbs, "#123 (alice)="+same, "#130 (bob)="+callee, "#140 (carol)="+v2)
	if err != nil {
		t.Fatalf("overlap: %v\n%s", err, errOut)
	}
	wantOut := "Overlaps with #123 (alice): ChargeCard changed in both\n" +
		"Overlaps with #130 (bob): changes Tax, called by Refund\n"
	if out != wantOut {
		t.Errorf("text output:\n%s\nwant:\n%s", out, wantOut)
	}
	if !strings.Contains(errOut, "skipped #140 (carol):") {
		t.Errorf("the skipped file is not named on stderr: %q", errOut)
	}

	out, _, err = runSplit(t, root, "overlap", thisAbs, "#140="+v2)
	if err != nil || out != "" {
		t.Errorf("no overlap printed %q (err %v), want nothing", out, err)
	}

	out, _, err = runSplit(t, root, "--json", "overlap", thisAbs, "#123 (alice)="+same, "#140 (carol)="+v2)
	if err != nil {
		t.Fatalf("overlap --json: %v", err)
	}
	var doc struct {
		SchemaVersion *int   `json:"schema_version"`
		This          string `json:"this"`
		Compared      int    `json:"compared"`
		Overlaps      []struct {
			Other string `json:"other"`
			Kind  string `json:"kind"`
			Ours  struct {
				Symbol string `json:"symbol"`
				FQN    string `json:"fqn"`
				File   string `json:"file"`
				Line   int    `json:"line"`
			} `json:"ours"`
			Theirs struct {
				Symbol string `json:"symbol"`
			} `json:"theirs"`
		} `json:"overlaps"`
		Skipped []struct {
			Other  string `json:"other"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if doc.SchemaVersion == nil || doc.This != thisAbs || doc.Compared != 1 || len(doc.Overlaps) != 1 || len(doc.Skipped) != 1 {
		t.Fatalf("json = %s", out)
	}
	o := doc.Overlaps[0]
	if o.Other != "#123 (alice)" || o.Kind != "same_symbol" || o.Ours.FQN != "pay.ChargeCard" || o.Theirs.Symbol != "ChargeCard" {
		t.Errorf("overlap = %+v", o)
	}
	if doc.Skipped[0].Other != "#140 (carol)" {
		t.Errorf("skipped = %+v", doc.Skipped)
	}

	// report pr --overlap reads that output into the comment.
	saved := filepath.Join(t.TempDir(), "overlap.json")
	if err := os.WriteFile(saved, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	comment, err := run(t, root, "report", "pr", "--overlap", saved)
	if err != nil {
		t.Fatalf("report pr --overlap: %v\n%s", err, comment)
	}
	if !strings.Contains(comment, "Overlaps with \\#123 \\(alice\\): ChargeCard changed in both") {
		t.Errorf("the comment does not name the overlap:\n%s", comment)
	}
}

// TestPRCommentNamesOverlappingPullRequests: report pr --overlap adds one
// short line per other pull request, escaped and capped; no overlap adds
// nothing.
func TestPRCommentNamesOverlappingPullRequests(t *testing.T) {
	parallelTest(t)
	rep := &report.OverlapReport{Compared: 2}
	for _, name := range []string{"A", "B", "C", "D", "E"} {
		rep.Overlaps = append(rep.Overlaps, report.Overlap{Other: "#123 (alice)", Kind: report.OverlapSameSymbol,
			Ours: report.OverlapSymbol{Symbol: name}, Theirs: report.OverlapSymbol{Symbol: name}})
	}
	rep.Overlaps = append(rep.Overlaps, report.Overlap{Other: "#130 (bob)", Kind: report.OverlapChangesCaller,
		Ours: report.OverlapSymbol{Symbol: "Refund"}, Theirs: report.OverlapSymbol{Symbol: "@team_x"}})
	got := report.RenderPR(report.PRInput{Overlap: rep})
	if !strings.Contains(got, "#### Overlapping pull requests") {
		t.Fatalf("no overlap section:\n%s", got)
	}
	if !strings.Contains(got, "A changed in both; B changed in both; C changed in both; and 2 more") {
		t.Errorf("overlaps on one line are not capped at three:\n%s", got)
	}
	if strings.Contains(got, "@team_x") {
		t.Errorf("a symbol name reached the comment as a mention:\n%s", got)
	}
	if !strings.Contains(got, ", a caller of Refund") {
		t.Errorf("the caller overlap is not stated:\n%s", got)
	}
	if none := report.RenderPR(report.PRInput{Overlap: &report.OverlapReport{Compared: 3}}); strings.Contains(none, "Overlapping") {
		t.Errorf("a report with no overlap added a section:\n%s", none)
	}
}
