package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBenchScoresALookupCaseFile(t *testing.T) {
	parallelTest(t)
	root := finalFixture(t)
	cases := filepath.Join(t.TempDir(), "lookup.yml")
	if err := os.WriteFile(cases, []byte(`
- id: wrong-case
  query: transactionservice
  class: case
  expect: [TransactionService.java:TransactionService]
- id: qualified
  query: TransactionService.updateStatus
  class: qualified
  expect: [TransactionService.updateStatus]
- id: held
  query: NoSuchThingAnywhere
  class: typo
  held_out: true
  expect: [MarketingReport]
`), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, root, "bench", cases)
	if err != nil {
		t.Fatalf("bench: %v\n%s", err, out)
	}
	for _, want := range []string{"P@1", "P@5", "R@5", "held out", "tuning", "class qualified", "fuzzy", "qualified"} {
		if !strings.Contains(out, want) {
			t.Errorf("text report lacks %q:\n%s", want, out)
		}
	}

	out, err = run(t, root, "--json", "bench", cases)
	if err != nil {
		t.Fatalf("bench --json: %v\n%s", err, out)
	}
	var got struct {
		Tuning  struct{ Cases, Passed int } `json:"tuning"`
		HeldOut struct {
			Cases     int     `json:"cases"`
			RecallAt5 float64 `json:"recall_at_5"`
		} `json:"held_out"`
		Results []struct {
			CaseID       string  `json:"case_id"`
			Rung         string  `json:"rung"`
			PrecisionAt1 float64 `json:"precision_at_1"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if got.Tuning.Cases != 2 || got.Tuning.Passed != 2 || got.HeldOut.Cases != 1 || got.HeldOut.RecallAt5 != 0 {
		t.Fatalf("rates: %+v\n%s", got, out)
	}

	if _, err := run(t, root, "bench", cases, "--fail-on-regression"); err == nil {
		t.Error("--fail-on-regression did not fail on a lookup case that missed")
	}
}

func TestBenchRejectsAFileMixingTasksAndQueries(t *testing.T) {
	parallelTest(t)
	root := finalFixture(t)
	cases := filepath.Join(t.TempDir(), "mixed.yml")
	if err := os.WriteFile(cases, []byte("- id: a\n  task: t\n  expect: [A]\n- id: b\n  query: B\n  class: typo\n  expect: [B]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "bench", cases); err == nil || !strings.Contains(err.Error(), "mixes") {
		t.Fatalf("a mixed file was accepted: %v\n%s", err, out)
	}
}
