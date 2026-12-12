package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
)

// Tests for impact --json's summary form, impact-summary/2 (extra task X1).
// On pay-core the flat seeds array was 109 KB of a 136 KB answer: 200 seeds
// from 6 files, each repeating its 120-character path three times, 153 of
// them reaching nothing, cut by count and ordered by file.

// syntheticDiff is a report of n seeds spread over files long paths, every
// seed reaching one symbol unless reach says otherwise; seed i scores i%97,
// and the seed named "top" scores 100.
func syntheticDiff(n, files int, reach func(i int) int) impact.DiffReport {
	rep := impact.DiffReport{BaseRev: "HEAD~1", HeadRev: "HEAD", SeedsFound: n}
	long := strings.Repeat("deeply/nested/module/", 6)
	for i := 0; i < n; i++ {
		path := fmt.Sprintf("%sservice%02d/handlers_and_their_helpers.go", long, i%files)
		name := fmt.Sprintf("Handler%04d.ServeRequest", i)
		score := i % 97
		if i == n/2 {
			name, score = "top", 100
		}
		r := impact.Report{Risk: impact.Risk{Level: "moderate", Score: score}}
		for j := 0; j < reach(i); j++ {
			r.Direct = append(r.Direct, impact.Impacted{Symbol: capability.Symbol{ID: int64(100000 + j)}})
		}
		rep.Seeds = append(rep.Seeds, impact.Seed{
			Symbol:     capability.Symbol{ID: int64(i + 1), Name: name, FQN: path + ":" + name, Kind: "method", FilePath: path, Exported: true},
			ChangeKind: acquiregit.ChangeModified, IndexedPath: path, Report: r,
		})
	}
	return rep
}

func encodeSummary(t *testing.T, s impactDiffSummary) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := emitJSON(&b, s); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// (a) A thousand changed symbols over twenty long-pathed files print in
// under 120 KB (30k tokens at four bytes a token), riskiest first, and the
// answer says it was cut and where the next page starts.
func TestImpactSummaryStaysUnderItsByteBudgetRiskiestFirst(t *testing.T) {
	parallelTest(t)
	rep := syntheticDiff(1000, 20, func(int) int { return 1 })
	s := summariseDiff(rep, impactSummaryArgs{})
	out := encodeSummary(t, s)
	if len(out) > 120<<10 {
		t.Errorf("summary is %d bytes; want at most %d", len(out), 120<<10)
	}
	if len(s.Files) == 0 || len(s.Files[0].Seeds) == 0 || s.Files[0].Seeds[0].Name != "top" {
		t.Fatalf("the riskiest seed is not first: %+v", s.Files)
	}
	if s.SeedsTotal != 1000 || !s.SeedsTruncated || s.SeedsShown == 0 || s.SeedsShown >= 1000 || s.SeedsNextOffset != s.SeedsShown {
		t.Errorf("total %d shown %d truncated %v next %d", s.SeedsTotal, s.SeedsShown, s.SeedsTruncated, s.SeedsNextOffset)
	}
	if s.Format != impact.SummaryFormat || s.Seeds != nil {
		t.Errorf("format %q, flat seeds %d", s.Format, len(s.Seeds))
	}

	// --limit 0 lifts the budget: every seed.
	all := summariseDiff(rep, impactSummaryArgs{LimitSet: true})
	if all.SeedsShown != 1000 || all.SeedsTruncated {
		t.Errorf("--limit 0 showed %d, truncated %v", all.SeedsShown, all.SeedsTruncated)
	}
	// --limit and --offset page the ranked list; the budget still applies.
	pg := summariseDiff(rep, impactSummaryArgs{Offset: 1, Limit: 2, LimitSet: true})
	if pg.SeedsShown != 2 || pg.SeedsOffset != 1 || pg.SeedsNextOffset != 3 || !pg.SeedsTruncated {
		t.Errorf("offset 1 limit 2: shown %d offset %d next %d", pg.SeedsShown, pg.SeedsOffset, pg.SeedsNextOffset)
	}
	if pg.Files[0].Seeds[0].Name == "top" {
		t.Error("offset 1 repeated the first page's riskiest seed")
	}
}

// (b) A changed symbol that reaches nothing is counted in its file's
// unreached, not listed; a file whose every change reaches nothing is still
// named, with its count.
func TestImpactSummaryCountsUnreachedSeedsInsteadOfListingThem(t *testing.T) {
	parallelTest(t)
	rep := syntheticDiff(6, 3, func(i int) int {
		if i == 0 || i == 3 {
			return 2
		}
		return 0
	})
	s := summariseDiff(rep, impactSummaryArgs{})
	if s.SeedsTotal != 6 || s.SeedsUnreached != 4 || s.SeedsShown != 2 || s.SeedsTruncated {
		t.Errorf("total %d unreached %d shown %d truncated %v", s.SeedsTotal, s.SeedsUnreached, s.SeedsShown, s.SeedsTruncated)
	}
	pathOf := func(k int) string { return rep.Seeds[k].FilePath }
	got := map[string][2]int{}
	for _, f := range s.Files {
		got[f.Path] = [2]int{len(f.Seeds), f.Unreached}
	}
	want := map[string][2]int{pathOf(0): {2, 0}, pathOf(1): {0, 2}, pathOf(2): {0, 2}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("files (listed, unreached) = %v; want %v", got, want)
	}
	if len(s.Files) != 3 || s.Files[0].Path != pathOf(0) {
		t.Errorf("the file with reached seeds is not first: %+v", s.Files)
	}
}

// (c) A file's path is printed once: indexed_path only when it differs, and
// a seed's name without the path its fqn starts with.
func TestImpactSummaryPrintsEachPathOnce(t *testing.T) {
	parallelTest(t)
	rep := syntheticDiff(40, 4, func(int) int { return 1 })
	renamed := rep.Seeds[1].FilePath
	for i := range rep.Seeds {
		if rep.Seeds[i].FilePath == renamed {
			rep.Seeds[i].ChangeKind, rep.Seeds[i].IndexedPath = acquiregit.ChangeRenamed, "old/name.go"
		}
	}
	s := summariseDiff(rep, impactSummaryArgs{})
	out := string(encodeSummary(t, s))
	for _, f := range s.Files {
		if n := strings.Count(out, f.Path); n != 1 {
			t.Errorf("%s appears %d times", f.Path, n)
		}
		if (f.IndexedPath != "") != (f.Path == renamed) {
			t.Errorf("%s: indexed_path %q", f.Path, f.IndexedPath)
		}
	}
	if !strings.Contains(out, `"indexed_path": "old/name.go"`) {
		t.Error("the renamed file's indexed path is missing")
	}
}

// (d) Decoding the summary gives back the shown seeds as the report has
// them, in rank order, with the counts.
func TestImpactSummaryDecodesToTheSameSeeds(t *testing.T) {
	parallelTest(t)
	rep := syntheticDiff(300, 7, func(i int) int { return i % 3 })
	s := summariseDiff(rep, impactSummaryArgs{})
	got, info, err := impact.DecodeDiffJSON(encodeSummary(t, s))
	if err != nil {
		t.Fatal(err)
	}
	var reached []impact.Seed
	for _, sd := range impact.RankSeeds(rep.Seeds) {
		if len(sd.Report.Direct)+len(sd.Report.Indirect) > 0 {
			reached = append(reached, sd)
		}
	}
	if len(got.Seeds) != s.SeedsShown || info.SeedsShown != s.SeedsShown || info.SeedsTotal != 300 || info.SeedsUnreached != s.SeedsUnreached {
		t.Fatalf("decoded %d seeds, info %+v; summary shown %d", len(got.Seeds), info, s.SeedsShown)
	}
	// Decoded seeds come back grouped by file, files in rank order.
	wantByID := map[int64]impact.Seed{}
	for _, sd := range reached[:s.SeedsShown] {
		wantByID[sd.ID] = sd
	}
	for _, g := range got.Seeds {
		w, ok := wantByID[g.ID]
		if !ok {
			t.Errorf("decoded seed %d was not shown", g.ID)
			continue
		}
		if g.FQN != w.FQN || g.FilePath != w.FilePath || g.IndexedPath != w.IndexedPath || g.Kind != w.Kind ||
			g.Exported != w.Exported || g.ChangeKind != w.ChangeKind || g.Report.Risk.Score != w.Report.Risk.Score {
			t.Errorf("seed %d decoded as %+v; want %+v", g.ID, g.Symbol, w.Symbol)
		}
		if info.Reach[g.ID] != [2]int{len(w.Report.Direct), len(w.Report.Indirect)} {
			t.Errorf("seed %d reach %v", g.ID, info.Reach[g.ID])
		}
	}
}

// (e) report pr reads the summary and the --detail form to the same comment.
func TestReportPRReadsTheSummaryAsItReadsTheDetail(t *testing.T) {
	parallelTest(t)
	r := impactFixture(t)
	dir := t.TempDir()
	files := map[string][]string{
		"summary.json": {"--base", "HEAD~1", "--head", "HEAD"},
		"detail.json":  {"--base", "HEAD~1", "--head", "HEAD", "--detail"},
	}
	comments := map[string]string{}
	for name, args := range files {
		out, err := execImpact(t, r.root, true, args...)
		if err != nil {
			t.Fatalf("impact %v: %v\n%s", args, err, out)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(out), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := run(t, r.root, "report", "pr", "--impact", p)
		if err != nil {
			t.Fatalf("report pr --impact %s: %v\n%s", name, err, c)
		}
		comments[name] = c
	}
	if comments["summary.json"] != comments["detail.json"] {
		t.Errorf("the summary and the detail read differently:\n--- summary\n%s\n--- detail\n%s", comments["summary.json"], comments["detail.json"])
	}
	if !strings.Contains(comments["summary.json"], "risk") {
		t.Errorf("no verdict:\n%s", comments["summary.json"])
	}
}

// (f) The keys impact-summary/2 prints, pinned.
func TestImpactSummaryKeysArePinned(t *testing.T) {
	parallelTest(t)
	rep := syntheticDiff(4, 2, func(i int) int { return i % 2 })
	rep.Seeds[1].Exported, rep.Seeds[1].Report.Truncated = false, true
	rep.Seeds[1].FQN = "pkg.Other"
	rep.Seeds[3].IndexedPath = "was/here.go"
	s := summariseDiff(rep, impactSummaryArgs{Limit: 1, LimitSet: true})
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(encodeSummary(t, s), &doc); err != nil {
		t.Fatal(err)
	}
	keys := func(m map[string]json.RawMessage) string {
		var k []string
		for key := range m {
			k = append(k, key)
		}
		sort.Strings(k)
		return strings.Join(k, " ")
	}
	const wantTop = "base_rev changed_files completeness detail_hint files format head_rev impacted impacted_total impacted_truncated " +
		"revision_matches_range risk schema_version seeds_found seeds_limit seeds_next_offset seeds_offset seeds_shown seeds_total seeds_truncated " +
		"seeds_unreached truncated unknown"
	if got := keys(doc); got != wantTop {
		t.Errorf("top-level keys:\n got %s\nwant %s", got, wantTop)
	}
	s = summariseDiff(rep, impactSummaryArgs{})
	var files []map[string]json.RawMessage
	b, _ := json.Marshal(s.Files)
	_ = json.Unmarshal(b, &files)
	fileKeys, seedKeys := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		for k := range f {
			fileKeys[k] = true
		}
		var seeds []map[string]json.RawMessage
		_ = json.Unmarshal(f["seeds"], &seeds)
		for _, sd := range seeds {
			for k := range sd {
				seedKeys[k] = true
			}
		}
	}
	setOf := func(m map[string]bool) string {
		var k []string
		for key := range m {
			k = append(k, key)
		}
		slices.Sort(k)
		return strings.Join(k, " ")
	}
	if got, want := setOf(fileKeys), "change_kind indexed_path path seeds unreached"; got != want {
		t.Errorf("file keys %q, want %q", got, want)
	}
	if got, want := setOf(seedKeys), "direct exported fqn id indirect kind name risk_level risk_score truncated"; got != want {
		t.Errorf("seed keys %q, want %q", got, want)
	}
}

// report pr reads impact JSON through impact.DecodeDiffJSON, which refuses a
// format it does not know rather than read it as an empty report.
func TestReportPRRefusesAnImpactFormatItDoesNotKnow(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	im := writeJSONFixture(t, t.TempDir(), "impact.json",
		`{"format":"impact-summary/9","base_rev":"a","head_rev":"b","files":[],"impacted":[],"risk":{"level":"low","score":0}}`)
	out, err := run(t, root, "report", "pr", "--impact", im)
	if err == nil || !strings.Contains(err.Error(), "impact-summary/9") {
		t.Errorf("report pr read an unknown format: err=%v\n%s", err, out)
	}
}
