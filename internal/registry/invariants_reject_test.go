package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func TestARejectedInvariantIsNeverDelivered(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	reg := New(db)

	inv, err := reg.AddInvariant(ctx, Invariant{
		TargetKind: TargetSymbol, TargetKey: "pkg/pay/pack.go::PackMessage",
		Title: "Never log the PIN block", Body: "PCI DSS 3.4.", Severity: "block", ProposedBy: "agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.ApproveInvariant(ctx, inv.ID, "reviewer", ""); err != nil {
		t.Fatal(err)
	}
	if err := reg.RejectInvariant(ctx, inv.ID); err != nil {
		t.Fatalf("RejectInvariant: %v", err)
	}
	got, err := reg.GetInvariant(ctx, inv.ID)
	if err != nil || got.Status != "rejected" {
		t.Fatalf("after reject: %+v, %v; want status rejected", got, err)
	}
	delivered, err := reg.ApprovedInvariantsForTargets(ctx, "pkg/pay/pack.go", "pkg/pay/pack.go::PackMessage", nil, 5, 1500)
	if err != nil || len(delivered) != 0 {
		t.Errorf("a rejected invariant was delivered: %+v, %v", delivered, err)
	}
	if err := reg.RejectInvariant(ctx, "no-such-id"); !errors.Is(err, ErrNotFound) {
		t.Errorf("rejecting an unknown id = %v; want ErrNotFound", err)
	}
}
