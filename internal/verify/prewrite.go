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
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/observe"
)

// VerifyDiag represents an individual compiler or LSP diagnostic.
type VerifyDiag struct {
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Severity string `json:"severity"` // "error" | "warning"
	Message  string `json:"message"`
}

// VerifyResult reports the outcome of a pre-write shadow overlay check.
type VerifyResult struct {
	Verifier    string       `json:"verifier"` // "gopls" | "tsserver" | "pyright" | "static_index_fallback"
	Passed      bool         `json:"passed"`
	LatencyMs   int64        `json:"latency_ms"`
	Diagnostics []VerifyDiag `json:"diagnostics,omitempty"`
}

// PreWriteChecker provides pre-write compilation and symbol verification
// over in-memory shadow overlays without touching files on disk.
type PreWriteChecker struct {
	mu        sync.RWMutex
	cb        *observe.CircuitBreaker
	timeout   time.Duration
	lspRunner func(ctx context.Context, path, content string) ([]VerifyDiag, error)
}

// NewPreWriteChecker creates a PreWriteChecker with bounded timeouts and circuit breaking.
func NewPreWriteChecker() *PreWriteChecker {
	cb := observe.NewCircuitBreaker()
	cb.FailThreshold = 3
	cb.Cooldown = 60 * time.Second
	return &PreWriteChecker{
		cb:      cb,
		timeout: 1500 * time.Millisecond,
	}
}

// SetLSPRunner injects an LSP runner (primarily for testing or custom language servers).
func (p *PreWriteChecker) SetLSPRunner(fn func(ctx context.Context, path, content string) ([]VerifyDiag, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lspRunner = fn
}

// VerifySymbols checks the proposed content against the compiler / LSP overlay.
// It enforces a 1500ms hard deadline and falls back to static_index_fallback
// if the circuit breaker is open or LSP execution fails/times out.
func (p *PreWriteChecker) VerifySymbols(ctx context.Context, path string, proposedContent string) VerifyResult {
	start := time.Now()

	p.mu.RLock()
	runner := p.lspRunner
	cb := p.cb
	timeout := p.timeout
	p.mu.RUnlock()

	// If no custom runner, or circuit breaker is open, fall back immediately
	if runner == nil || !cb.Allow() {
		return p.staticFallback(path, proposedContent, time.Since(start))
	}

	lspCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	type result struct {
		diags []VerifyDiag
		err   error
	}
	ch := make(chan result, 1)

	go func() {
		diags, err := runner(lspCtx, path, proposedContent)
		ch <- result{diags: diags, err: err}
	}()

	select {
	case <-lspCtx.Done():
		cb.RecordFailure()
		// Gracefully degrade to static_index_fallback on timeout
		return p.staticFallback(path, proposedContent, time.Since(start))
	case res := <-ch:
		if res.err != nil {
			cb.RecordFailure()
			return p.staticFallback(path, proposedContent, time.Since(start))
		}
		cb.RecordSuccess()

		ext := strings.ToLower(filepath.Ext(path))
		verifierName := "lsp"
		switch ext {
		case ".go":
			verifierName = "gopls"
		case ".ts", ".js":
			verifierName = "tsserver"
		case ".py":
			verifierName = "pyright"
		}

		passed := len(res.diags) == 0
		return VerifyResult{
			Verifier:    verifierName,
			Passed:      passed,
			LatencyMs:   time.Since(start).Milliseconds(),
			Diagnostics: res.diags,
		}
	}
}

func (p *PreWriteChecker) staticFallback(path string, content string, elapsed time.Duration) VerifyResult {
	ext := strings.ToLower(filepath.Ext(path))
	var diags []VerifyDiag

	if ext == ".go" {
		fset := token.NewFileSet()
		_, err := parser.ParseFile(fset, path, content, parser.AllErrors)
		if err != nil {
			var sList scanner.ErrorList
			if errors.As(err, &sList) {
				for _, se := range sList {
					diags = append(diags, VerifyDiag{
						Line:     se.Pos.Line,
						Column:   se.Pos.Column,
						Severity: "error",
						Message:  se.Msg,
					})
				}
			} else {
				diags = append(diags, VerifyDiag{
					Line:     1,
					Column:   1,
					Severity: "error",
					Message:  fmt.Sprintf("parse error: %v", err),
				})
			}
		}
	}

	return VerifyResult{
		Verifier:    "static_index_fallback",
		Passed:      len(diags) == 0,
		LatencyMs:   elapsed.Milliseconds(),
		Diagnostics: diags,
	}
}
