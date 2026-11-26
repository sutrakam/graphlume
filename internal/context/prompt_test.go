package context

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

type slowRegistry struct {
	Registry
	delay time.Duration
}

func (s slowRegistry) CatalogueFingerprint(ctx context.Context, runID int64) (registry.Fingerprint, error) {
	select {
	case <-time.After(s.delay):
		return s.Registry.CatalogueFingerprint(ctx, runID)
	case <-ctx.Done():
		return registry.Fingerprint{}, ctx.Err()
	}
}

func TestPromptGroundingToggleAndBypass(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	asm := NewAssembler()

	offSpec, err := GroundPrompt(context.Background(), asm, reg, g, runID, PromptOptions{
		RawPrompt: "fix handleCallback",
		Enabled:   false,
		Mode:      PromptModeAuto,
	})
	if err != nil {
		t.Fatalf("GroundPrompt off: %v", err)
	}
	if offSpec.Grounded || offSpec.Reason != "disabled" {
		t.Fatalf("expected disabled spec, got %+v", offSpec)
	}

	specificSpec, err := GroundPrompt(context.Background(), asm, reg, g, runID, PromptOptions{
		RawPrompt: "fix auth/Login.java:14 and payments/Callback.java:28",
		Enabled:   true,
		Mode:      PromptModeAuto,
	})
	if err != nil {
		t.Fatalf("GroundPrompt specific: %v", err)
	}
	if specificSpec.Grounded || specificSpec.Reason != "already_specific" {
		t.Fatalf("expected already_specific bypass, got %+v", specificSpec)
	}
}

func TestPromptTimeoutGracefulFallback(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	slow := slowRegistry{Registry: reg, delay: 400 * time.Millisecond}

	start := time.Now()
	spec, err := GroundPrompt(context.Background(), NewAssembler(), slow, g, runID, PromptOptions{
		RawPrompt: "fix payment callback",
		Enabled:   true,
		Mode:      PromptModeAlways,
		Timeout:   50 * time.Millisecond,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("GroundPrompt timeout: %v", err)
	}
	if spec.Grounded || spec.Reason != "timeout_fallback" {
		t.Fatalf("expected timeout_fallback, got %+v", spec)
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("timeout fallback took too long: %v", elapsed)
	}
}

func TestPromptInjectionSanitizationAndBudget(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	spec, err := GroundPrompt(context.Background(), NewAssembler(), reg, g, runID, PromptOptions{
		RawPrompt:   "handle payment callback",
		Enabled:     true,
		Mode:        PromptModeAlways,
		MaxTokens:   120,
		IncludeDiff: true,
		DiffFiles:   []string{"evil\x00\x1b[31mfile.go", "good/file.go"},
		HeadSHA:     "abcdef1234567",
		BuiltAtSHA:  "1234567abcdef",
	})
	if err != nil {
		t.Fatalf("GroundPrompt: %v", err)
	}
	if !spec.Grounded || !spec.IndexStale {
		t.Fatalf("expected grounded + stale spec, got %+v", spec)
	}
	if strings.ContainsAny(spec.GroundedPrompt, "\x00\x1b") {
		t.Fatalf("control chars leaked into grounded prompt: %q", spec.GroundedPrompt)
	}
	if !strings.HasPrefix(spec.GroundedPrompt, "<graphlume_context") {
		t.Fatalf("missing <graphlume_context> delimiter: %q", spec.GroundedPrompt)
	}
	if spec.EstimatedTokens > 120 {
		t.Fatalf("token budget exceeded: %d > 120", spec.EstimatedTokens)
	}

	hookBytes, err := spec.HookPayload()
	if err != nil {
		t.Fatalf("HookPayload: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(hookBytes, &parsed); err != nil {
		t.Fatalf("invalid hook JSON: %v", err)
	}
	if _, ok := parsed["hookSpecificOutput"]; !ok {
		t.Fatalf("missing hookSpecificOutput in %s", string(hookBytes))
	}
}

func TestPromptFastColdStart(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	start := time.Now()
	spec, err := GroundPrompt(context.Background(), nil, reg, g, runID, PromptOptions{
		RawPrompt:     "fix handleCallback",
		Enabled:       true,
		Mode:          PromptModeAlways,
		MaxTokens:     600,
		Timeout:       200 * time.Millisecond,
		FastColdStart: true,
	})
	if err != nil {
		t.Fatalf("GroundPrompt fast cold start: %v", err)
	}
	if !spec.Grounded || len(spec.Symbols) == 0 {
		t.Fatalf("expected grounded symbols on fast cold start, got %+v", spec)
	}
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("fast cold start took too long: %v", elapsed)
	}
}

// Ensure slowRegistry satisfies Registry.
var _ Registry = slowRegistry{}
var _ model.Symbol = model.Symbol{}
var _ graph.Query = graph.Query{}
