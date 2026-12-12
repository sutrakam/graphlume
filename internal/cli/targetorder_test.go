package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func TestTargetOrderPutsProductionBeforeTestFakesThenMostReferenced(t *testing.T) {
	syms := []registry.SymbolHit{
		{ID: 1, FilePath: "a/registry_test.go", FQN: "a/registry_test.go:fakeRegistry.Find"},
		{ID: 2, FilePath: "b/tour.go", FQN: "b/tour.go:tourSource.Find"},
		{ID: 3, FilePath: "c/query.go", FQN: "c/query.go:Registry.Find"},
		{ID: 4, FilePath: "fixtures/x/Repo.java", FQN: "fixtures/x/Repo.java:Repo.Find"},
	}
	// The fake is the most referenced; production still leads, and among
	// production definitions the more referenced one is first.
	orderTargets(syms, map[int64]int{1: 50, 2: 1, 3: 9, 4: 0})
	got := []int64{syms[0].ID, syms[1].ID, syms[2].ID, syms[3].ID}
	want := []int64{3, 2, 1, 4}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
}
