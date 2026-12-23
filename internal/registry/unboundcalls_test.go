package registry

import (
	"context"
	"reflect"
	"testing"
)

// UnboundCallsWithin counts, per definition, the calls inside its lines the
// index found candidates for and did not bind, or has not resolved yet. A call
// that matched nothing in the index, or one already bound, is not counted, and
// neither is a call outside every listed definition.
func TestUnboundCallsWithinCountsAmbiguousAndPendingCallsInTheSpan(t *testing.T) {
	ctx := context.Background()
	reg, runID, ids := fileCallerFixture(t)

	got, err := reg.UnboundCallsWithin(ctx, runID, []int64{ids["helper"], ids["target"]})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]int{ids["helper"]: 1, ids["target"]: 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("all pending: got %v, want %v", got, want)
	}

	// target's call is bound, helper's is ambiguous: only helper counts.
	if _, err := reg.db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'resolved'
		WHERE index_run_id = ? AND file_id = ?`, runID, ids["b.ts"]); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'ambiguous'
		WHERE index_run_id = ? AND file_id = ? AND start_line = 12`, runID, ids["a.test.ts"]); err != nil {
		t.Fatal(err)
	}
	if got, err = reg.UnboundCallsWithin(ctx, runID, []int64{ids["helper"], ids["target"]}); err != nil {
		t.Fatal(err)
	}
	if want := map[int64]int{ids["helper"]: 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after binding: got %v, want %v", got, want)
	}

	// A call that matched nothing here is a call out of the repository.
	if _, err := reg.db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'unresolved'
		WHERE index_run_id = ? AND file_id = ?`, runID, ids["a.test.ts"]); err != nil {
		t.Fatal(err)
	}
	if got, err = reg.UnboundCallsWithin(ctx, runID, []int64{ids["helper"]}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("unresolved calls counted: %v", got)
	}
}
