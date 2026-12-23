package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// impact --enumerate lists one symbol's direct sites by bucket, counts every
// bucket on every page, names the next page, and refuses the diff's flags.
func TestImpactEnumerateCommandPagesBuckets(t *testing.T) {
	parallelTest(t)
	root := briefProject(t)

	out, err := run(t, root, "--json", "impact", "--enumerate", "Charge", "--limit", "1")
	if err != nil {
		t.Fatalf("impact --enumerate: %v\n%s", err, out)
	}
	var page struct {
		Counts struct {
			CompilerProven int `json:"compiler_proven"`
			ReviewRequired int `json:"review_required"`
			LowConfidence  int `json:"low_confidence"`
		} `json:"counts"`
		CompilerProven []json.RawMessage `json:"compiler_proven"`
		ReviewRequired []struct {
			Caller struct {
				Name string `json:"name"`
			} `json:"caller"`
			File string `json:"file"`
			Line int    `json:"line"`
		} `json:"review_required"`
		LowConfidence []json.RawMessage `json:"low_confidence"`
		Total         int               `json:"total"`
		NextOffset    int               `json:"next_offset"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	sum := page.Counts.CompilerProven + page.Counts.ReviewRequired + page.Counts.LowConfidence
	if page.Total != 1 || sum != 1 || page.NextOffset != 0 {
		t.Fatalf("Charge has one caller (main): total %d, counts %+v, next %d\n%s", page.Total, page.Counts, page.NextOffset, out)
	}
	if page.CompilerProven == nil || page.LowConfidence == nil {
		t.Errorf("an empty bucket is absent rather than an empty list:\n%s", out)
	}

	text, err := run(t, root, "impact", "--enumerate", "Charge")
	if err != nil {
		t.Fatalf("impact --enumerate: %v\n%s", err, text)
	}
	for _, want := range []string{"Charge (services/billing/charge.go:", "1 direct site(s)", "cmd/shop/main.go:", "not a safe automated rewrite"} {
		if !strings.Contains(text, want) {
			t.Errorf("output does not say %q:\n%s", want, text)
		}
	}

	for _, args := range [][]string{
		{"impact", "--enumerate", "Charge", "--base", "HEAD"},
		{"impact", "--enumerate", "Charge", "--min-confidence", "high"},
		{"impact", "--enumerate", ""},
		{"impact", "--enumerate", "NoSuchSymbol"},
		{"impact", "--enumerate", "Charge", "--offset", "-1"},
	} {
		if _, err := run(t, root, args...); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
