package verify

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPreWriteCatchesUndefinedSymbol(t *testing.T) {
	checker := NewPreWriteChecker()

	// Broken Go code with syntax / unresolved token error
	brokenContent := `package broken

func Foo() {
	undefinedVariable.DoSomething(
}
`
	res := checker.VerifySymbols(context.Background(), "broken.go", brokenContent)
	if res.Passed {
		t.Fatalf("expected pre-write check to fail on broken code")
	}
	if res.Verifier != "static_index_fallback" {
		t.Errorf("expected verifier static_index_fallback, got %s", res.Verifier)
	}
	if len(res.Diagnostics) == 0 {
		t.Fatalf("expected diagnostics for broken code")
	}

	foundLine := false
	for _, d := range res.Diagnostics {
		if d.Line > 0 {
			foundLine = true
			break
		}
	}
	if !foundLine {
		t.Errorf("expected line number > 0 in diagnostics")
	}
}

func TestLSPCircuitBreakerFallback(t *testing.T) {
	checker := NewPreWriteChecker()
	checker.timeout = 50 * time.Millisecond // fast test timeout

	// Mock LSP that hangs indefinitely
	checker.SetLSPRunner(func(ctx context.Context, path, content string) ([]VerifyDiag, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
			return nil, nil
		}
	})

	validContent := `package valid

func Add(a, b int) int {
	return a + b
}
`

	// Trigger timeouts to trip the circuit breaker (3 threshold)
	for i := 0; i < 3; i++ {
		res := checker.VerifySymbols(context.Background(), "calc.go", validContent)
		if res.Verifier != "static_index_fallback" {
			t.Errorf("run %d: expected fallback on timeout, got %s", i, res.Verifier)
		}
	}

	// Circuit breaker should now be open
	res := checker.VerifySymbols(context.Background(), "calc.go", validContent)
	if res.Verifier != "static_index_fallback" {
		t.Errorf("expected open circuit breaker to fall back immediately, got %s", res.Verifier)
	}
	if !res.Passed {
		t.Errorf("valid Go code should pass static fallback: %v", res.Diagnostics)
	}
}

func TestLSPRunnerPasses(t *testing.T) {
	checker := NewPreWriteChecker()
	checker.SetLSPRunner(func(ctx context.Context, path, content string) ([]VerifyDiag, error) {
		if path == "error.go" {
			return []VerifyDiag{
				{Line: 10, Column: 5, Severity: "error", Message: "undefined symbol: Missing"},
			}, nil
		}
		return nil, nil
	})

	res := checker.VerifySymbols(context.Background(), "error.go", "package error")
	if res.Passed {
		t.Errorf("expected error.go to fail")
	}
	if res.Verifier != "gopls" {
		t.Errorf("expected gopls verifier, got %s", res.Verifier)
	}

	resOK := checker.VerifySymbols(context.Background(), "ok.go", "package ok")
	if !resOK.Passed {
		t.Errorf("expected ok.go to pass")
	}
}

var _ = errors.New
