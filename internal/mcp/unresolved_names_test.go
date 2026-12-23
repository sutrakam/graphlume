package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// unresolvedElsewhere has a function with one bound caller, a call spelled
// "settle" that bound to nothing, and a call spelled "other" that bound to
// nothing.
func unresolvedElsewhere(b *indexBuilder) {
	b.file("pay/pay.go", "go", 60, fn("settle", 1, 10), fn("charge", 20, 30), fn("refund", 40, 50))
	b.call(symKey("pay/pay.go", "charge", 20), symKey("pay/pay.go", "settle", 1), "settle", "", "pay/pay.go", 22, model.ConfidenceHigh)
	b.ref("pay/pay.go", "other", "x", 45, registry.ResolutionUnresolved, "")
	b.ref("pay/pay.go", "other", "x", 46, registry.ResolutionUnresolved, "")
}

func TestCallersFlagsMissingWhenNameUnresolved(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, func(b *indexBuilder) {
		unresolvedElsewhere(b)
		b.ref("pay/pay.go", "settle", "svc", 47, registry.ResolutionUnresolved, "")
		b.ref("pay/pay.go", "settle", "svc", 48, registry.ResolutionUnresolved, "")
	})
	text := mustAnswer(t, fs, "callers", map[string]any{"name": "settle"})
	if !strings.Contains(text, "callers may be missing: 2 unresolved calls named settle") {
		t.Errorf("an unresolved call spelled like the target is not flagged:\n%s", text)
	}
}

func TestCallersNoFlagWhenNameAbsent(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, unresolvedElsewhere)
	text := mustAnswer(t, fs, "callers", map[string]any{"name": "settle"})
	if strings.Contains(text, "callers may be missing") {
		t.Errorf("a name with no unresolved call is flagged because another name has some:\n%s", text)
	}
}

func TestCallersFlagsMissingForUnresolvedConstructorCall(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, func(b *indexBuilder) {
		unresolvedElsewhere(b)
		b.superRef("pay/pay.go", "settle", 47, "reference.call.new", registry.ResolutionUnresolved, "")
	})
	text := mustAnswer(t, fs, "callers", map[string]any{"name": "settle"})
	if !strings.Contains(text, "callers may be missing: 1 unresolved call named settle") {
		t.Errorf("an unresolved constructor call is not flagged:\n%s", text)
	}
}
