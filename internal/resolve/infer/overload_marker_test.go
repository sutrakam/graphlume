package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// TestOverloadMarkerIsTheRegistrys: answers find an overload chosen by guess by
// this text in the edge's detail (registry.OverloadChoices).
func TestOverloadMarkerIsTheRegistrys(t *testing.T) {
	if overloadedMarker != registry.OverloadMarker {
		t.Fatalf("infer writes %q, registry reads %q", overloadedMarker, registry.OverloadMarker)
	}
}
