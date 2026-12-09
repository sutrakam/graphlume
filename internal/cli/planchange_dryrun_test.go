package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// plan-change --symbols is a dry run of an edit: it names what the planned
// code touches and reports each planned target the index lacks as not in it.
func TestPlanChangeDryRunCombinesWhatTheEditTouches(t *testing.T) {
	parallelTest(t)
	root := briefProject(t)
	out, err := run(t, root, "--json", "plan-change",
		"--symbols", "Charge,ChargeV2", "--files", "./services/billing/charge.go,services/billing/ledger.go")
	if err != nil {
		t.Fatalf("plan-change --symbols: %v\n%s", err, out)
	}
	var rep struct {
		Symbols []struct {
			Target struct {
				Name string `json:"name"`
			} `json:"target"`
			Callers []struct {
				Caller struct {
					Name string `json:"name"`
				} `json:"caller"`
			} `json:"callers"`
		} `json:"planned_symbols"`
		Files   []string `json:"planned_files"`
		Missing []struct {
			Target, Kind, Reason string
		} `json:"missing"`
		Tables []struct {
			Name   string `json:"name"`
			Access string `json:"access"`
		} `json:"tables"`
		ConfigKeys []struct {
			Name string `json:"name"`
		} `json:"config_keys"`
		PolicyRules []struct {
			Rule string `json:"rule"`
		} `json:"policy_rules"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(rep.Symbols) != 1 || rep.Symbols[0].Target.Name != "Charge" ||
		len(rep.Symbols[0].Callers) != 1 || rep.Symbols[0].Callers[0].Caller.Name != "main" {
		t.Errorf("planned symbols = %+v, want Charge called by main", rep.Symbols)
	}
	if strings.Join(rep.Files, ",") != "services/billing/charge.go" {
		t.Errorf("planned files = %v", rep.Files)
	}
	missing := map[string]string{}
	for _, m := range rep.Missing {
		missing[m.Target] = m.Kind + ": " + m.Reason
	}
	for target, want := range map[string]string{
		"ChargeV2":                   "symbol: not in index (new, excluded, or misspelled)",
		"services/billing/ledger.go": "file: not in index (new, excluded, or misspelled)",
	} {
		if missing[target] != want {
			t.Errorf("missing[%s] = %q, want %q", target, missing[target], want)
		}
	}
	tables := map[string]bool{}
	for _, tb := range rep.Tables {
		tables[tb.Name+" "+tb.Access] = true
	}
	if !tables["payments WRITE"] || !tables["ledger WRITE"] {
		t.Errorf("tables = %+v, want payments and ledger written", rep.Tables)
	}
	if len(rep.ConfigKeys) == 0 || rep.ConfigKeys[0].Name != "BILLING_DSN" {
		t.Errorf("config keys = %+v, want BILLING_DSN", rep.ConfigKeys)
	}
	if len(rep.PolicyRules) != 1 || rep.PolicyRules[0].Rule != "forbid_edge" {
		t.Errorf("policy rules = %+v, want the forbid_edge rule", rep.PolicyRules)
	}
	if strings.Contains(out, "s3cr3t") {
		t.Errorf("a configuration value reached the dry run:\n%s", out)
	}

	text, err := run(t, root, "plan-change", "--symbols", "Charge,ChargeV2")
	if err != nil {
		t.Fatalf("plan-change --symbols: %v\n%s", err, text)
	}
	for _, want := range []string{
		"Dry run of 1 planned symbol(s) in 1 planned file(s).",
		"ChargeV2 (symbol): not in index (new, excluded, or misspelled)",
		"1 exact or high caller(s) to update", "WRITE payments", "BILLING_DSN",
		"Policy rules governing the planned files:",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output does not say %q:\n%s", want, text)
		}
	}

	for _, args := range [][]string{
		{"plan-change", "Charge", "--symbols", "Refund"},
		{"plan-change", "--symbols", "Charge", "--min-confidence", "high"},
		{"plan-change"},
		{"plan-change", "--symbols", ""},
	} {
		if _, err := run(t, root, args...); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
