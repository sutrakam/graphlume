package impact

import (
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability"
)

// The flat seeds array plan 2 printed (and files saved from it) still decodes:
// each entry is a symbol with its counts and risk beside it.
func TestDecodeDiffJSONReadsTheOldFlatForm(t *testing.T) {
	old := []byte(`{"base_rev":"HEAD~1","head_rev":"HEAD","seeds_found":3,
	  "seeds":[{"symbol_id":7,"name":"Charge","fqn":"svc/pay.go:Service.Charge","kind":"method","file_path":"svc/pay.go","exported":true,
	            "change_kind":"modified","indexed_path":"svc/pay.go","direct":2,"indirect":5,"risk_level":"high","risk_score":71},
	           {"symbol_id":8,"name":"old","fqn":"svc/old.go:old","kind":"function","file_path":"svc/old.go",
	            "change_kind":"renamed","indexed_path":"svc/older.go","direct":0,"indirect":0,"risk_level":"low","risk_score":0,"truncated":true}],
	  "impacted":[],"risk":{"level":"high","score":71},"riskiest_seed":"Service.Charge"}`)
	rep, info, err := DecodeDiffJSON(old)
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != "" || rep.BaseRev != "HEAD~1" || rep.RiskiestSeed != "Service.Charge" || rep.SeedsFound != 3 {
		t.Errorf("decoded %+v / %+v", rep, info)
	}
	if len(rep.Seeds) != 2 {
		t.Fatalf("seeds = %d, want 2", len(rep.Seeds))
	}
	a, b := rep.Seeds[0], rep.Seeds[1]
	if a.ID != 7 || a.FQN != "svc/pay.go:Service.Charge" || a.FilePath != "svc/pay.go" || !a.Exported ||
		a.ChangeKind != git.ChangeModified || a.Report.Risk.Level != "high" || a.Report.Risk.Score != 71 {
		t.Errorf("first seed = %+v", a)
	}
	if b.IndexedPath != "svc/older.go" || !b.Report.Truncated {
		t.Errorf("second seed = %+v", b)
	}
	if got := info.Reach[7]; got != [2]int{2, 5} {
		t.Errorf("reach of 7 = %v, want [2 5]", got)
	}
	if info.SeedsTotal != 2 || info.SeedsShown != 2 {
		t.Errorf("an old file lists every seed: total %d shown %d", info.SeedsTotal, info.SeedsShown)
	}
}

// --detail prints each seed's whole report; that decodes as it always did,
// with the counts taken from the report.
func TestDecodeDiffJSONReadsTheDetailForm(t *testing.T) {
	detail := []byte(`{"base_rev":"a","head_rev":"b","seeds_found":1,
	  "seeds":[{"symbol_id":7,"name":"Charge","fqn":"svc/pay.go:Service.Charge","kind":"method","file_path":"svc/pay.go","exported":true,
	            "change_kind":"modified","indexed_path":"svc/pay.go",
	            "report":{"direct":[{"symbol_id":9,"name":"x","depth":1,"confidence":"high"}],"indirect":[],"risk":{"level":"medium","score":40}}}],
	  "impacted":[{"symbol_id":9,"name":"x","depth":1,"confidence":"high"}]}`)
	rep, info, err := DecodeDiffJSON(detail)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Seeds) != 1 || len(rep.Seeds[0].Report.Direct) != 1 || rep.Seeds[0].Report.Risk.Score != 40 {
		t.Fatalf("detail seeds = %+v", rep.Seeds)
	}
	if info.Reach[7] != [2]int{1, 0} || len(rep.Impacted) != 1 {
		t.Errorf("reach = %v, impacted %d", info.Reach[7], len(rep.Impacted))
	}
}

// summary/2 lists seeds under their file; the decoder rebuilds each Seed from
// the file's path: FQN is path:name unless the entry kept its own fqn, and
// IndexedPath is the path unless the file says otherwise.
func TestDecodeDiffJSONRebuildsSeedsFromTheirFiles(t *testing.T) {
	sum := []byte(`{"format":"impact-summary/2","base_rev":"a","head_rev":"b","seeds_found":4,
	  "files":[{"path":"svc/pay.go","change_kind":"modified","unreached":1,
	            "seeds":[{"id":7,"name":"Service.Charge","kind":"method","direct":2,"indirect":5,"risk_level":"high","risk_score":71},
	                     {"id":3,"name":"helper","fqn":"pay.helper","kind":"function","exported":false,"direct":1,"indirect":0,"risk_level":"low","risk_score":5,"truncated":true}]},
	           {"path":"svc/new.go","change_kind":"renamed","indexed_path":"svc/old.go","unreached":0,
	            "seeds":[{"id":4,"name":"Run","kind":"function","direct":1,"indirect":1,"risk_level":"low","risk_score":9}]}],
	  "seeds_total":4,"seeds_shown":3,"seeds_unreached":1,"seeds_offset":0,"seeds_limit":0,"seeds_truncated":false,
	  "impacted":[]}`)
	rep, info, err := DecodeDiffJSON(sum)
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != SummaryFormat || info.SeedsTotal != 4 || info.SeedsShown != 3 || info.SeedsUnreached != 1 {
		t.Errorf("info = %+v", info)
	}
	want := []Seed{
		{Symbol: capability.Symbol{ID: 7, Name: "Service.Charge", FQN: "svc/pay.go:Service.Charge", Kind: "method", FilePath: "svc/pay.go", Exported: true},
			ChangeKind: git.ChangeModified, IndexedPath: "svc/pay.go", Report: Report{Risk: Risk{Level: "high", Score: 71}}},
		{Symbol: capability.Symbol{ID: 3, Name: "helper", FQN: "pay.helper", Kind: "function", FilePath: "svc/pay.go"},
			ChangeKind: git.ChangeModified, IndexedPath: "svc/pay.go", Report: Report{Risk: Risk{Level: "low", Score: 5}, Truncated: true}},
		{Symbol: capability.Symbol{ID: 4, Name: "Run", FQN: "svc/new.go:Run", Kind: "function", FilePath: "svc/new.go", Exported: true},
			ChangeKind: git.ChangeRenamed, IndexedPath: "svc/old.go", Report: Report{Risk: Risk{Level: "low", Score: 9}}},
	}
	if len(rep.Seeds) != len(want) {
		t.Fatalf("seeds = %d, want %d", len(rep.Seeds), len(want))
	}
	for i, w := range want {
		g := rep.Seeds[i]
		if g.Symbol != w.Symbol || g.ChangeKind != w.ChangeKind || g.IndexedPath != w.IndexedPath ||
			g.Report.Risk.Level != w.Report.Risk.Level || g.Report.Risk.Score != w.Report.Risk.Score || g.Report.Truncated != w.Report.Truncated {
			t.Errorf("seed %d = %+v\nwant %+v", i, g, w)
		}
	}
	if info.Reach[7] != [2]int{2, 5} || info.Reach[4] != [2]int{1, 1} {
		t.Errorf("reach = %v", info.Reach)
	}
}

// Riskiest first: risk score, then how much each reaches, then name; the
// input is not reordered.
func TestRankSeedsPutsTheRiskiestFirst(t *testing.T) {
	seed := func(name string, score, direct int) Seed {
		return Seed{Symbol: capability.Symbol{Name: name, FQN: "f.go:" + name}, Report: Report{Risk: Risk{Score: score}, Direct: make([]Impacted, direct)}}
	}
	in := []Seed{seed("b", 10, 1), seed("a", 10, 1), seed("c", 50, 0), seed("d", 10, 3)}
	got := RankSeeds(in)
	var names []string
	for _, s := range got {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"c", "d", "a", "b"}) {
		t.Errorf("ranked %v; want c (score), d (reach), then a, b by name", names)
	}
	if in[0].Name != "b" {
		t.Error("RankSeeds reordered its input")
	}
}

func TestSummarySeedNameDropsOnlyItsOwnPathPrefix(t *testing.T) {
	for _, tc := range []struct {
		sym       capability.Symbol
		name, fqn string
	}{
		{capability.Symbol{Name: "Charge", FQN: "svc/pay.go:Service.Charge", FilePath: "svc/pay.go"}, "Service.Charge", ""},
		{capability.Symbol{Name: "helper", FQN: "pay.helper", FilePath: "svc/pay.go"}, "helper", "pay.helper"},
		{capability.Symbol{Name: "x", FQN: "other/x.go:x", FilePath: "svc/pay.go"}, "x", "other/x.go:x"},
	} {
		s := SummarySeedOf(Seed{Symbol: tc.sym})
		if s.Name != tc.name || s.FQN != tc.fqn {
			t.Errorf("%+v -> name %q fqn %q; want %q %q", tc.sym, s.Name, s.FQN, tc.name, tc.fqn)
		}
	}
}

// TestSummaryStatesExportOnlyWhereItIsKnown: the index's exported flag follows
// the first letter of the name, which is the rule of Go and of no other
// language: `public T fromJson()` is not to be called unexported.
func TestSummaryStatesExportOnlyWhereItIsKnown(t *testing.T) {
	java := SummarySeedOf(Seed{Symbol: capability.Symbol{ID: 1, Name: "fromJson", FQN: "a/Gson.java:Gson.fromJson", FilePath: "a/Gson.java"}})
	if java.Exported != nil {
		t.Errorf("a Java method is stated exported=%v", *java.Exported)
	}
	goLower := SummarySeedOf(Seed{Symbol: capability.Symbol{ID: 2, Name: "helper", FQN: "a/a.go:helper", FilePath: "a/a.go"}})
	if goLower.Exported == nil || *goLower.Exported {
		t.Errorf("an unexported Go function is not stated unexported: %v", goLower.Exported)
	}
}
