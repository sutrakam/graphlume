package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

func TestMCPJustInTimeInvariantsDelivery(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	ctx := context.Background()

	// Seed approved (block/warn/info) + pending + stale invariants.
	_, err := fs.srv.deps.Registry.AddInvariant(ctx, registry.Invariant{
		TargetKind: registry.TargetFile,
		TargetKey:  "svc/flow.go",
		Title:      "Preserve flow ordering",
		Body:       "Never bypass validation before calling middle.",
		Severity:   registry.SeverityBlock,
		Status:     registry.StatusApproved,
		ProposedBy: "human:satya",
		ApprovedBy: "human:satya",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fs.srv.deps.Registry.AddInvariant(ctx, registry.Invariant{
		TargetKind: registry.TargetModule,
		TargetKey:  "svc/*",
		Title:      "Service module rule",
		Body:       "Keep context propagation intact.",
		Severity:   registry.SeverityWarn,
		Status:     registry.StatusApproved,
		ProposedBy: "human:satya",
		ApprovedBy: "human:satya",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fs.srv.deps.Registry.AddInvariant(ctx, registry.Invariant{
		TargetKind: registry.TargetFile,
		TargetKey:  "svc/flow.go",
		Title:      "Pending agent note",
		Body:       "Should never appear.",
		Severity:   registry.SeverityBlock,
		Status:     registry.StatusPending,
		ProposedBy: "agent:claude",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Call callers on `middle` (or skeleton/explore) -> svc/flow.go is in items.
	res := callTool(t, fs.sess, "callers", map[string]any{"name": "middle"})
	if res.IsError {
		t.Fatalf("callers failed: %s", resultText(res))
	}
	got := structured(t, res.StructuredContent)
	if len(got.Invariants) != 2 {
		t.Fatalf("got %d invariants, want 2: %+v", len(got.Invariants), got.Invariants)
	}
	if got.Invariants[0].Severity != registry.SeverityBlock || got.Invariants[1].Severity != registry.SeverityWarn {
		t.Fatalf("wrong severity order: %+v", got.Invariants)
	}
	txt := resultText(res)
	if !strings.Contains(txt, "Preserve flow ordering") || strings.Contains(txt, "Pending agent note") {
		t.Fatalf("rendered text invariants mismatch:\n%s", txt)
	}

	// Verify 5-item / 1.5 KB cap even when many approved invariants exist.
	for i := 0; i < 8; i++ {
		_, err := fs.srv.deps.Registry.AddInvariant(ctx, registry.Invariant{
			TargetKind: registry.TargetRepo,
			TargetKey:  "*",
			Title:      "Repo cap invariant",
			Body:       strings.Repeat("x", 350),
			Severity:   registry.SeverityInfo,
			Status:     registry.StatusApproved,
			ProposedBy: "human:satya",
			ApprovedBy: "human:satya",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	res2 := callTool(t, fs.sess, "callers", map[string]any{"name": "middle"})
	got2 := structured(t, res2.StructuredContent)
	if len(got2.Invariants) > registry.DefaultMCPMaxItems {
		t.Fatalf("got %d invariants, exceeds max %d", len(got2.Invariants), registry.DefaultMCPMaxItems)
	}
	b, _ := json.Marshal(got2.Invariants)
	if len(b) > registry.DefaultMCPMaxBytes+128 {
		t.Fatalf("invariants payload %d bytes exceeds 1.5KB cap", len(b))
	}
}
