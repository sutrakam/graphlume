package mcp

import (
	"strings"
	"testing"
)

func TestRunDiffComparesTwoRunsOfThisIndex(t *testing.T) {
	parallelTest(t)
	f := &fakeReports{out: map[string]ReportOutput{
		"diff|json": {Stdout: []byte(`{"base":{"run_id":3,"files":10,"symbols":50,"edges":90,"parse_failures":0},` +
			`"head":{"run_id":4,"files":11,"symbols":52,"edges":95,"parse_failures":0},` +
			`"symbols":[{"change":"symbol_added","key":{"path":"a.go","fqn":"a.New","kind":"function"}},` +
			`{"change":"symbol_removed","key":{"path":"a.go","fqn":"a.Old","kind":"function"}}],` +
			`"edges":[{"change":"edge_added"}],"caveats":{"comparable":true,"digests_equal":false,"unreliable_files":0}}`)},
	}}
	fs := newFullServer(t, seedChain, withReports(f))
	out, text, isErr := reportResult(t, fs, "rundiff", map[string]any{"from": "3", "to": "-4"})
	if isErr {
		t.Fatalf("rundiff failed:\n%s", text)
	}
	if !strings.Contains(text, "Run 3 to run 4: 2 definition change(s), 1 relationship change(s), 0 route change(s), 0 table change(s).") {
		t.Errorf("summary:\n%s", text)
	}
	c := f.jsonCall("diff")
	if !containsStr(c, "--from=3") || !containsStr(c, "--to=-4") {
		t.Errorf("the refs are not passed as flag values: %v", c)
	}
	if len(out["symbols"].([]any)) != 2 {
		t.Errorf("structured result is not the command's JSON: %v", out)
	}
}

func TestRunDiffNeedsFromAndSaysWhenRunsAreNotComparable(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withReports(&fakeReports{}))
	// from is declared required in the schema, so a client sees it before
	// calling, and a call without it is refused naming the argument.
	if _, text, isErr := reportResult(t, fs, "rundiff", map[string]any{}); !isErr || !strings.Contains(text, `"from"`) {
		t.Errorf("no from: isErr=%v\n%s", isErr, text)
	}
	f := &fakeReports{out: map[string]ReportOutput{
		"diff|json": {Stdout: []byte(`{"base":{"run_id":1},"head":{"run_id":2},"caveats":{"comparable":false}}`)},
	}}
	fs = newFullServer(t, seedChain, withReports(f))
	if _, text, _ := reportResult(t, fs, "rundiff", map[string]any{"from": "1"}); !strings.Contains(text, "not fully comparable") {
		t.Errorf("an incomparable pair is not flagged:\n%s", text)
	}
	for _, a := range f.jsonCall("diff") {
		if strings.HasPrefix(a, "--to") {
			t.Errorf("an empty to must leave the default (the committed run), got %q", a)
		}
	}
}
