package capability

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
)

// slowText is a registry whose text index never answers in time.
type slowText struct {
	*fakeRegistry
}

func (slowText) UnrecordedMentions(ctx context.Context, _ int64, _ string, _ []registry.DefSpan) (registry.UnrecordedMentions, error) {
	<-ctx.Done()
	return registry.UnrecordedMentions{}, ctx.Err()
}

func (slowText) IncomingEdgeCounts(context.Context, int64, []int64) (map[int64]int, error) {
	return nil, nil
}

// TestTheUsedAsAValueCheckStopsAtItsTimeBudget: a check that outlives its
// budget returns what it has and says it stopped, and is not an error. A
// caller's own cancellation is still an error.
func TestTheUsedAsAValueCheckStopsAtItsTimeBudget(t *testing.T) {
	t.Parallel()
	reg := &fakeRegistry{symbols: map[string][]registry.SymbolIndexEntry{
		"handle": {{ID: 1, Name: "handle", FQN: "a.go:handle", Kind: "function", FilePath: "a.go"}},
	}}
	deps := NewDeps(slowText{reg}, fakeGraph{})
	tgt := Target{SymbolID: 1, Name: "handle", FQN: "a.go:handle", Kind: "function", FilePath: "a.go", Line: 1}

	start := time.Now()
	vu, err := deps.ValueUse(context.Background(), 1, tgt, nil, nil)
	if err != nil {
		t.Fatalf("a check that ran out of time is an answer, not an error: %v", err)
	}
	if !vu.OutOfTime || vu.Checked != 0 || len(vu.Uses) != 0 {
		t.Errorf("ValueUse = %+v, want out of time with nothing checked", vu)
	}
	// Not found is not the same as not looked for.
	if !vu.Any() || !vu.Unfinished() || vu.OfData() || !strings.Contains(vu.Lead(), "handle: the search") {
		t.Errorf("ValueUse = %+v, want the target reported as not checked: %q", vu, vu.Lead())
	}
	if took := time.Since(start); took > TextBudget+2*time.Second {
		t.Errorf("the check took %s, far over its %s budget", took, TextBudget)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := deps.ValueUse(ctx, 1, tgt, nil, nil); err == nil {
		t.Error("the caller's own cancellation was swallowed as if it were the time budget")
	}
}

// TestAConstructorIsNeverCheckedForUseAsAValue: its name is its type's.
func TestAConstructorIsNeverCheckedForUseAsAValue(t *testing.T) {
	t.Parallel()
	for fqn, want := range map[string]bool{
		"src/Config.cs:LoggerConfiguration.LoggerConfiguration": true,
		"src/Guard.cs:Guard.AgainstNull":                        false,
		"lib/app.js:respond":                                    false,
		"a/b.rs:CommandSet.new":                                 false,
	} {
		if got := constructorLike(fqn); got != want {
			t.Errorf("constructorLike(%q) = %v, want %v", fqn, got, want)
		}
	}
}

// pathText answers for the target and is late, or knows nothing, for a name on
// the path to it.
type pathText struct {
	*fakeRegistry
	late bool
}

func (p pathText) UnrecordedMentions(ctx context.Context, _ int64, name string, _ []registry.DefSpan) (registry.UnrecordedMentions, error) {
	switch {
	case name == "handle":
		return registry.UnrecordedMentions{Known: true, Complete: true}, nil
	case p.late:
		<-ctx.Done()
		return registry.UnrecordedMentions{}, ctx.Err()
	}
	return registry.UnrecordedMentions{}, nil
}

func (pathText) IncomingEdgeCounts(context.Context, int64, []int64) (map[int64]int, error) {
	return nil, nil
}

// TestANameOnThePathThatWasNotCheckedIsNamed: the check of the target finished
// and the one of what reaches it did not, or could not. Nothing was found, and
// an answer that lists nothing must not call that a fact (audit F17).
func TestANameOnThePathThatWasNotCheckedIsNamed(t *testing.T) {
	t.Parallel()
	for late, why := range map[bool]string{true: "stopped at its time limit", false: "too many files"} {
		reg := &fakeRegistry{symbols: map[string][]registry.SymbolIndexEntry{
			"handle": {{ID: 1, Name: "handle", FQN: "a.go:handle", Kind: "function", FilePath: "a.go"}},
			"route":  {{ID: 2, Name: "route", FQN: "a.go:route", Kind: "function", FilePath: "a.go"}},
		}}
		deps := NewDeps(pathText{reg, late}, fakeGraph{})
		tgt := Target{SymbolID: 1, Name: "handle", FQN: "a.go:handle", Kind: "function", FilePath: "a.go", Line: 1}
		idx, err := deps.SymbolIndex(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}
		vu, err := deps.ValueUse(context.Background(), 1, tgt, idx, []int64{2})
		if err != nil {
			t.Fatal(err)
		}
		if vu.Any() || vu.Settled() || vu.OutOfTime != late {
			t.Errorf("late=%v: ValueUse = %+v, want nothing found and the question open", late, vu)
		}
		if n := vu.UnreadNote(); !strings.Contains(n, "route") || !strings.Contains(n, why) || strings.Contains(n, "handle") {
			t.Errorf("late=%v: note %q, want route and %q", late, n, why)
		}
	}
}

func TestACheckThatFoundNothingIsSettled(t *testing.T) {
	if v := (ValueUse{Checked: 1}); !v.Settled() || v.UnreadNote() != "" {
		t.Errorf("a finished check is not settled: %+v %q", v, v.UnreadNote())
	}
}
