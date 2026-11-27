package supplychain

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestNoUsableRecordIsNotACleanResult reproduces the fail-open: a directory
// holding only JSON that is not OSV produced "0 advisories" and passed every
// gate.
func TestNoUsableRecordIsNotACleanResult(t *testing.T) {
	rep := analyzeFixture(t, fixtureIndex(), map[string]string{"hello.json": `{"hello": "world"}`}, Options{})
	for _, level := range []GateLevel{GateReferenced, GateImported, GateAffected} {
		if len(rep.Gate(level)) == 0 {
			t.Errorf("--fail-on %s passed on a directory with no OSV record in it", level)
		}
	}
}

// TestStaleAdvisoriesAreNotACleanResult: records last modified in 2020 clear
// yaml.v3 and the report passed as clean.
func TestStaleAdvisoriesAreNotACleanResult(t *testing.T) {
	old := `{"id": "T-OLD", "modified": "2020-01-02T03:04:05Z", "affected": [{"package": {"ecosystem": "Go", ` +
		`"name": "gopkg.in/yaml.v3"}, "ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}, {"fixed": "3.0.0"}]}]}]}`
	rep := analyzeFixture(t, fixtureIndex(), map[string]string{"old.json": old}, Options{})
	if len(rep.Findings) != 0 {
		t.Fatalf("findings = %d, want none: yaml.v3 3.0.1 is outside the range", len(rep.Findings))
	}
	if len(rep.Gate(GateAffected)) == 0 {
		t.Error("--fail-on affected passed on advisories last modified in 2020")
	}
}

func TestEvaluateAdvisoryData(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	src := func(s AdvisorySource) AdvisorySet { return AdvisorySet{Sources: []AdvisorySource{s}} }
	cases := []struct {
		name string
		set  AdvisorySet
		want DataStatus
	}{
		{"no source at all", AdvisorySet{}, DataMissing},
		{"only withdrawn records", src(AdvisorySource{Path: "d", Records: 2}), DataMissing},
		{"fresh records", src(AdvisorySource{Path: "d", Records: 3, Usable: 3, NewestModified: now.Add(-2 * time.Hour)}), DataOK},
		{"no record carries modified", src(AdvisorySource{Path: "d", Records: 3, Usable: 3}), DataStale},
		{"eight days old", src(AdvisorySource{Path: "d", Records: 1, Usable: 1, NewestModified: now.Add(-8 * 24 * time.Hour)}), DataStale},
		{"a clean scanner report an hour old", src(AdvisorySource{Path: "scan.json", QueryResults: 1, QueryResultTime: now.Add(-time.Hour)}), DataOK},
		{"two days in the future", src(AdvisorySource{Path: "d", Records: 1, Usable: 1, NewestModified: now.Add(48 * time.Hour)}), DataStale},
		{"one good source, one empty", AdvisorySet{Sources: []AdvisorySource{
			{Path: "a", Records: 1, Usable: 1, NewestModified: now}, {Path: "b"}}}, DataMissing},
		{"fresh, with an unreadable file", AdvisorySet{
			Sources:    []AdvisorySource{{Path: "d", Records: 1, Usable: 1, NewestModified: now}},
			Unreadable: []LoadProblem{{Path: "d/x.json", Reason: "truncated"}}}, DataIncomplete},
	}
	for _, tc := range cases {
		if got := EvaluateAdvisoryData(tc.set, now, DefaultMaxAge); got.Status != tc.want {
			t.Errorf("%s: status %s, want %s (%+v)", tc.name, got.Status, tc.want, got.Problems)
		}
	}

	stale := EvaluateAdvisoryData(src(AdvisorySource{Path: "d", Records: 1, Usable: 1,
		NewestModified: now.Add(-8 * 24 * time.Hour)}), now, DefaultMaxAge)
	raw, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"status":"stale_db"`, `"max_age":"168h0m0s"`, `"basis":"newest_modified"`,
		`"as_of":"2026-11-19T12:00:00Z"`, `"age":"192h0m0s"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("JSON lacks %s:\n%s", want, raw)
		}
	}
}

func TestLoadAdvisoriesAccountsForEachSource(t *testing.T) {
	dir := writeAdvisories(t, map[string]string{
		"a.json": `{"id": "T-A", "modified": "2026-11-20T00:00:00Z", "affected": []}`,
		"b.json": `{"id": "T-B", "modified": "2026-11-25T08:30:00.5Z", "withdrawn": "2026-11-25T08:30:00Z", "affected": []}`,
	})
	scan := filepath.Join(writeAdvisories(t, map[string]string{"scan.json": `{"results": []}`}), "scan.json")
	set, err := LoadAdvisories([]string{dir, scan})
	if err != nil {
		t.Fatalf("LoadAdvisories: %v", err)
	}
	if len(set.Sources) != 2 {
		t.Fatalf("sources = %+v, want one per path named", set.Sources)
	}
	d := set.Sources[0]
	if d.Path != dir || d.Records != 2 || d.Usable != 1 ||
		!d.NewestModified.Equal(time.Date(2026, 11, 25, 8, 30, 0, 5e8, time.UTC)) {
		t.Errorf("directory source = %+v: a withdrawn record still dates the database", d)
	}
	if s := set.Sources[1]; s.QueryResults != 1 || s.QueryResultTime.IsZero() || s.Usable != 0 {
		t.Errorf("scanner source = %+v, want one query result dated by its file", s)
	}
	if _, err := LoadAdvisories([]string{filepath.Join(dir, "nope")}); !errors.Is(err, ErrMissingDB) {
		t.Errorf("a missing path: err = %v, want ErrMissingDB", err)
	}
}
