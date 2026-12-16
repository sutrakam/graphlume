package mcp

import (
	"context"
	"strings"
	"testing"
)

func TestParseAndApplyFields(t *testing.T) {
	fields, err := parseFields([]string{"symbol,evidence", "why"})
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	want := []string{"name", "path", "line", "why"}
	if len(fields) != len(want) {
		t.Fatalf("got %v, want %v", fields, want)
	}
	for i := range want {
		if fields[i] != want[i] {
			t.Fatalf("fields[%d] = %q, want %q", i, fields[i], want[i])
		}
	}

	if _, err := parseFields([]string{"bogus"}); err == nil {
		t.Fatal("expected error for unknown field")
	}

	r := &Response{
		Summary:       "1 hit",
		IndexRevision: 1,
		IndexStatus:   "ready",
		Items: []Item{{
			Kind:       "function",
			Name:       "Run",
			FQN:        "pkg.Run",
			Path:       "main.go",
			Line:       10,
			EndLine:    25,
			Confidence: "exact",
			Source:     "compiler",
			Why:        "called by main",
			Excerpt:    "func Run() { return }",
		}},
	}
	r.applyFields(fields)
	it := r.Items[0]
	if it.Kind != "" || it.FQN != "" || it.Confidence != "" || it.Source != "" || it.Excerpt != "" {
		t.Fatalf("unrequested fields were not cleared: %+v", it)
	}
	if it.Name != "Run" || it.Path != "main.go" || it.Line != 10 || it.Why != "called by main" {
		t.Fatalf("requested fields were lost: %+v", it)
	}
	rendered := r.RenderText()
	if strings.Contains(rendered, "  Run") {
		t.Fatalf("expected no double space when kind is empty, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "- Run  main.go:10-25  (called by main)") {
		t.Fatalf("unexpected rendered row:\n%s", rendered)
	}
}

func TestParseContextView(t *testing.T) {
	if v, err := parseContextView(""); err != nil || v != contextViewRanges {
		t.Fatalf("empty view: got (%v, %v)", v, err)
	}
	if v, err := parseContextView("signatures"); err != nil || v != contextViewSignatures {
		t.Fatalf("signatures view: got (%v, %v)", v, err)
	}
	if v, err := parseContextView("outline"); err != nil || v != contextViewSignatures {
		t.Fatalf("outline view: got (%v, %v)", v, err)
	}
	if v, err := parseContextView("bodies"); err != nil || v != contextViewBodies {
		t.Fatalf("bodies view: got (%v, %v)", v, err)
	}
	if _, err := parseContextView("unknown"); err == nil {
		t.Fatal("expected error for unknown view")
	}
}

func TestEstimateCodeTokens(t *testing.T) {
	prose := strings.Repeat("hello world ", 20)
	if got, want := EstimateCodeTokens(prose), EstimateTokens(int64(len(prose))); got != want {
		t.Fatalf("prose EstimateCodeTokens = %d, want %d", got, want)
	}
	code := `func foo(a, b int) (int, error) { if a == 0 { return 0, errBad }; return a+b, nil }`
	if got, proseEst := EstimateCodeTokens(code), EstimateTokens(int64(len(code))); got <= proseEst {
		t.Fatalf("expected code token estimate (%d) > bytes/4 (%d)", got, proseEst)
	}
}

func TestOutlineContentEtagAndMergeParams(t *testing.T) {
	if !contentEtagActions["outline"] || !contentEtagActions["skeleton"] {
		t.Fatal("expected outline and skeleton in contentEtagActions")
	}
	args := frontdoorArgs{
		Action: "callers",
		Params: map[string]any{
			"name":   "Run",
			"limit":  5,
			"fields": []string{"symbol", "path"},
		},
	}
	if err := mergeParams(&args); err != nil {
		t.Fatalf("mergeParams: %v", err)
	}
	if args.Name != "Run" || args.Limit != 5 || len(args.Fields) != 2 {
		t.Fatalf("mergeParams did not populate fields: %+v", args)
	}

	s := &Server{}
	res, resp, err := s.describeFrontdoorAction(context.Background(), nil, "callers")
	if err != nil || res == nil || resp == nil || len(resp.Items) != 1 {
		t.Fatalf("describeFrontdoorAction failed: res=%v resp=%v err=%v", res, resp, err)
	}
	if resp.Items[0].Name != "callers" {
		t.Fatalf("unexpected describe item: %+v", resp.Items[0])
	}
}
