package compile

import (
	"testing"

	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
)

func TestPackExclusionsAreMarkedAsRanking(t *testing.T) {
	items := outOfScopeItems([]devctx.Exclusion{{Name: "X", Path: "a.go", Reason: "below budget"}})
	if len(items) != 1 || items[0].Origin != OriginRanking {
		t.Fatalf("items = %+v, want one with Origin %q", items, OriginRanking)
	}
}
