package verify

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/scanner"
	"go/token"
	"path/filepath"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/observe"
)

// Pre-write checking: the content an agent is about to write, checked in
// memory before it reaches the disk.
//
// WHAT IT CHECKS TODAY, AND WHAT IT DOES NOT. For Go it runs go/parser over
// the content: a syntax check, nothing more. Undefined names, wrong types,
// missing imports and every other error only a compiler sees pass it. It is
// labelled "go_syntax" so nobody reads it as a compiler's verdict. Every
// other language is reported as unverified, with Passed nil: there is no
// checker for it here, and "no checker" must never read as "no errors".
//
// The language-server seam (checker.server) exists for a real per-language
// checker to be plugged in. Nothing in production sets it yet; until
// something does, no result names a language server.

// Verifier names on a PrecheckResult.
const (
	// VerifierGoSyntax is go/parser over the content: syntax only.
	VerifierGoSyntax = "go_syntax"
	// VerifierNone means nothing checked the content.
	VerifierNone = "none"
)

// Reasons a PrecheckResult carries when it could not reach a verdict.
const (
	// ReasonUnverifiedLanguage: no checker here reads this file's language.
	ReasonUnverifiedLanguage = "unverified_language"
)

// PrecheckDiag is one diagnostic the checker reported.
type PrecheckDiag struct {
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Severity string `json:"severity"` // "error" | "warning"
	Message  string `json:"message"`
}

// PrecheckResult is the outcome of checking proposed content.
type PrecheckResult struct {
	// Verifier names what ran: VerifierGoSyntax, a language server's name, or
	// VerifierNone.
	Verifier string `json:"verifier"`
	// Passed is nil when nothing could check the content (see Reason). It is
	// never true for content no checker read.
	Passed *bool `json:"passed"`
	// Reason says why Passed is nil. Empty when a checker ran.
	Reason string `json:"reason,omitempty"`
	// Scope says what the verifier covers, so a pass is read for what it is.
	Scope       string         `json:"scope"`
	LatencyMs   int64          `json:"latency_ms"`
	Diagnostics []PrecheckDiag `json:"diagnostics,omitempty"`
}

// diagnosticServer checks content through a language server. The seam a real
// checker plugs into; see the file comment.
type diagnosticServer func(ctx context.Context, path, content string) ([]PrecheckDiag, error)

// PreWriteChecker checks proposed content in memory, without touching files
// on disk. One checker is meant to live as long as the server that owns it,
// so its breaker sees every call.
type PreWriteChecker struct {
	cb      *observe.CircuitBreaker
	timeout time.Duration
	server  diagnosticServer
}

// NewPreWriteChecker returns a checker with a 1.5 s deadline per call and a
// breaker that stops calling a failing language server.
func NewPreWriteChecker() *PreWriteChecker {
	cb := observe.NewCircuitBreaker()
	cb.FailThreshold = 3
	cb.Cooldown = 60 * time.Second
	return &PreWriteChecker{cb: cb, timeout: 1500 * time.Millisecond}
}

// Check checks proposed content for path. A language server is used when one
// is wired and its breaker is closed; otherwise Go content gets the syntax
// check and anything else comes back unverified.
func (p *PreWriteChecker) Check(ctx context.Context, path, content string) PrecheckResult {
	start := time.Now()
	if p.server != nil {
		if adm, admitted := p.cb.Allow(); admitted {
			if res, ok := p.viaServer(ctx, adm, path, content); ok {
				res.LatencyMs = time.Since(start).Milliseconds()
				return res
			}
		}
	}
	res := checkSyntax(path, content)
	res.LatencyMs = time.Since(start).Milliseconds()
	return res
}

// viaServer runs the language server under the deadline. ok is false when it
// failed or timed out, which the breaker records.
func (p *PreWriteChecker) viaServer(ctx context.Context, adm observe.Admission, path, content string) (PrecheckResult, bool) {
	sctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	type outcome struct {
		diags []PrecheckDiag
		err   error
	}
	ch := make(chan outcome, 1)
	go func() {
		d, err := p.server(sctx, path, content)
		ch <- outcome{d, err}
	}()
	select {
	case <-sctx.Done():
		adm.Failure()
		return PrecheckResult{}, false
	case o := <-ch:
		if o.err != nil {
			adm.Failure()
			return PrecheckResult{}, false
		}
		adm.Success()
		passed := !hasError(o.diags)
		return PrecheckResult{
			Verifier:    "language_server",
			Passed:      &passed,
			Scope:       "the language server's diagnostics for this file",
			Diagnostics: o.diags,
		}, true
	}
}

func hasError(diags []PrecheckDiag) bool {
	for _, d := range diags {
		if d.Severity == "error" {
			return true
		}
	}
	return false
}

// checkSyntax is the checker that needs nothing installed: go/parser for Go,
// and an honest "unverified" for everything else.
func checkSyntax(path, content string) PrecheckResult {
	if strings.ToLower(filepath.Ext(path)) != ".go" {
		return PrecheckResult{
			Verifier: VerifierNone,
			Reason:   ReasonUnverifiedLanguage,
			Scope:    "nothing: no checker here reads this language",
		}
	}
	var diags []PrecheckDiag
	if _, err := parser.ParseFile(token.NewFileSet(), path, content, parser.AllErrors); err != nil {
		var list scanner.ErrorList
		if errors.As(err, &list) {
			for _, se := range list {
				diags = append(diags, PrecheckDiag{Line: se.Pos.Line, Column: se.Pos.Column, Severity: "error", Message: se.Msg})
			}
		} else {
			diags = append(diags, PrecheckDiag{Line: 1, Column: 1, Severity: "error", Message: fmt.Sprintf("parse error: %v", err)})
		}
	}
	passed := len(diags) == 0
	return PrecheckResult{
		Verifier:    VerifierGoSyntax,
		Passed:      &passed,
		Scope:       "Go syntax only: undefined names, types and imports are not checked",
		Diagnostics: diags,
	}
}
