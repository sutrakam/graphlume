package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/pkg/model"
)

func TestPlanChangeToolPositive(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedMixedConfidence)
	ctx := context.Background()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "plan",
		Arguments: map[string]any{
			"symbol": "auth.Login",
		},
	})
	if err != nil {
		t.Fatalf("call plan: %v", err)
	}

	text := resultText(res)
	if !strings.Contains(text, "Change plan for") {
		t.Errorf("expected summary to contain 'Change plan for', got:\n%s", text)
	}
	if !strings.Contains(text, "Step 1:") {
		t.Errorf("expected plan to contain 'Step 1:', got:\n%s", text)
	}
}

func TestPlanChangeToolNegativeEmpty(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, nil)
	ctx := context.Background()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "plan",
		Arguments: map[string]any{
			"symbol": "",
		},
	})
	if err != nil {
		t.Fatalf("unexpected call error: %v", err)
	}
	if !res.IsError {
		t.Errorf("expected isError=true for empty symbol")
	}
}

func TestPlanChangeToolNegativeNotFound(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, nil)
	ctx := context.Background()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "plan",
		Arguments: map[string]any{
			"symbol": "NoSuchService",
		},
	})
	if err != nil {
		t.Fatalf("unexpected call error: %v", err)
	}
	text := resultText(res)
	if !strings.Contains(text, "No symbol named") && !strings.Contains(text, "not found") && !strings.Contains(text, "NoSuchService") {
		t.Errorf("expected guidance for missing symbol, got:\n%s", text)
	}
}

func TestDetectBlindspotsToolPositive(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, nil)
	ctx := context.Background()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "blindspots",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call blindspots: %v", err)
	}

	text := resultText(res)
	if !strings.Contains(text, "blindspots detected") {
		t.Errorf("expected output to mention blindspots, got:\n%s", text)
	}
}

// TestPlanNamesAFewTestFilesAndCountsTheRest: on a widely used symbol the list
// of test files was 95% of the plan.
func TestPlanNamesAFewTestFilesAndCountsTheRest(t *testing.T) {
	parallelTest(t)
	seed := func(files int) func(b *indexBuilder) {
		return func(b *indexBuilder) {
			b.file("pay/pay.go", "go", 20, fn("Pay", 1, 3))
			for i := range files {
				p := fmt.Sprintf("pay/case%02d_test.go", i)
				b.file(p, "go", 20, fn(fmt.Sprintf("TestCase%02d", i), 3, 6))
				b.call(symKey(p, fmt.Sprintf("TestCase%02d", i), 3), symKey("pay/pay.go", "Pay", 1), "Pay", "", p, 4, model.ConfidenceHigh)
			}
			b.wellBound("go", ".go")
		}
	}
	note := func(files int) string {
		text := mustAnswer(t, serverFor(t, seed(files)), "plan", map[string]any{"symbol": "Pay"})
		for _, l := range strings.Split(text, "\n") {
			if strings.Contains(l, "Covering tests to execute: ") {
				return l
			}
		}
		t.Fatalf("no covering tests in the plan:\n%s", text)
		return ""
	}
	if n := note(13); strings.Count(n, "_test.go") != maxPlanTestFiles || !strings.Contains(n, "and 3 more test file(s)") {
		t.Errorf("13 test files: %q", n)
	}
	if n := note(3); strings.Count(n, "_test.go") != 3 || strings.Contains(n, "more test file") {
		t.Errorf("3 test files are not all named: %q", n)
	}
}

// TestBlindspotsAreReadOncePerIndexState: a second call takes the report kept,
// and an index that changed is read again.
func TestBlindspotsAreReadOncePerIndexState(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, callersInTestsFirst)
	mustAnswer(t, fs, "blindspots", nil)
	first := fs.srv.blindspots.rep
	if first == nil {
		t.Fatal("the report was not kept")
	}
	mustAnswer(t, fs, "blindspots", map[string]any{"kind": "unresolved_call"})
	if fs.srv.blindspots.rep != first {
		t.Error("a second call over the same index audited it again")
	}
	fs.srv.blindspots.version += "-older"
	mustAnswer(t, fs, "blindspots", nil)
	if fs.srv.blindspots.rep == first {
		t.Error("a report of another index state was answered with")
	}
}
