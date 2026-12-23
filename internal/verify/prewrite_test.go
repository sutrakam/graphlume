package verify

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// A Go syntax error is reported with its line, by the verifier that is named
// for what it is: a syntax check.
func TestPrecheckReportsAGoSyntaxError(t *testing.T) {
	res := NewPreWriteChecker().Check(context.Background(), "broken.go", "package broken\n\nfunc Foo() {\n\tx.Do(\n}\n")
	if res.Verifier != VerifierGoSyntax {
		t.Fatalf("verifier = %q, want %q", res.Verifier, VerifierGoSyntax)
	}
	if res.Passed == nil || *res.Passed {
		t.Fatalf("passed = %v, want false", res.Passed)
	}
	if len(res.Diagnostics) == 0 || res.Diagnostics[0].Line < 4 {
		t.Fatalf("diagnostics = %+v, want one at the broken call", res.Diagnostics)
	}
}

// go_syntax is a syntax check: an undefined name parses, and the result must
// say it covers syntax only rather than claim the file compiles.
func TestPrecheckGoSyntaxSaysItIsSyntaxOnly(t *testing.T) {
	res := NewPreWriteChecker().Check(context.Background(), "ok.go", "package ok\n\nfunc F() { undefinedName.Do() }\n")
	if res.Passed == nil || !*res.Passed {
		t.Fatalf("passed = %v, want true: the content parses", res.Passed)
	}
	if res.Scope == "" || res.Verifier != VerifierGoSyntax {
		t.Fatalf("result %+v must name go_syntax and say what it covers", res)
	}
}

// No checker reads Python, TypeScript or anything else here, so those are
// unverified: Passed is nil, never true.
func TestPrecheckNeverPassesAnUncheckedLanguage(t *testing.T) {
	for _, path := range []string{"app.py", "web/index.ts", "Main.java", "lib.rs", "README"} {
		res := NewPreWriteChecker().Check(context.Background(), path, "this is not valid in any language (")
		if res.Passed != nil {
			t.Errorf("%s: passed = %v, want nil (unverified)", path, *res.Passed)
		}
		if res.Reason != ReasonUnverifiedLanguage || res.Verifier != VerifierNone {
			t.Errorf("%s: verifier %q reason %q, want %q %q", path, res.Verifier, res.Reason, VerifierNone, ReasonUnverifiedLanguage)
		}
	}
}

// A language server that hangs is cut off at the deadline, the breaker opens
// after three failures, and later calls skip the server entirely.
func TestPrecheckBreakerStopsCallingAHungServer(t *testing.T) {
	p := NewPreWriteChecker()
	p.timeout = 20 * time.Millisecond
	var calls atomic.Int32
	p.server = func(ctx context.Context, _, _ string) ([]PrecheckDiag, error) {
		calls.Add(1)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	for i := 0; i < 3; i++ {
		if res := p.Check(context.Background(), "calc.go", "package calc\n"); res.Verifier != VerifierGoSyntax {
			t.Fatalf("call %d: verifier %q, want the syntax fallback", i, res.Verifier)
		}
	}
	before := calls.Load()
	start := time.Now()
	res := p.Check(context.Background(), "calc.go", "package calc\n")
	if calls.Load() != before {
		t.Fatal("the breaker is open, yet the hung server was called again")
	}
	if time.Since(start) > 15*time.Millisecond || res.Verifier != VerifierGoSyntax {
		t.Fatalf("open breaker: verifier %q after %v, want an immediate syntax check", res.Verifier, time.Since(start))
	}
}

// A server that answers is used, and its diagnostics decide the verdict.
func TestPrecheckUsesAServerThatAnswers(t *testing.T) {
	p := NewPreWriteChecker()
	p.server = func(_ context.Context, path, _ string) ([]PrecheckDiag, error) {
		if path == "bad.go" {
			return []PrecheckDiag{{Line: 10, Column: 5, Severity: "error", Message: "undefined: Missing"}}, nil
		}
		if path == "err.go" {
			return nil, errors.New("server crashed")
		}
		return nil, nil
	}
	if res := p.Check(context.Background(), "bad.go", "package bad"); res.Passed == nil || *res.Passed || res.Verifier != "language_server" {
		t.Fatalf("bad.go: %+v, want a language-server failure", res)
	}
	if res := p.Check(context.Background(), "good.go", "package good"); res.Passed == nil || !*res.Passed {
		t.Fatalf("good.go: %+v, want a pass", res)
	}
	if res := p.Check(context.Background(), "err.go", "package err"); res.Verifier != VerifierGoSyntax {
		t.Fatalf("err.go: verifier %q, want the syntax fallback after a server error", res.Verifier)
	}
}
