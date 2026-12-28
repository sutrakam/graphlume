package capability

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// useText answers the check for uses with a fixed result, or, when slow, not
// before its time is up.
type useText struct {
	Registry
	defs  int
	slow  bool
	found registry.UnrecordedMentions
	asked *int
}

func (u useText) FindSymbolsByName(context.Context, int64, string, string, int) ([]registry.SymbolHit, error) {
	return make([]registry.SymbolHit, u.defs), nil
}

func (u useText) UnrecordedUses(ctx context.Context, _ int64, _, _, _ string, _ []registry.DefSpan) (registry.UnrecordedMentions, error) {
	*u.asked++
	if u.slow {
		<-ctx.Done()
		return registry.UnrecordedMentions{}, ctx.Err()
	}
	return u.found, nil
}

func (u useText) UnrecordedWrites(ctx context.Context, run int64, name, kind, lang string, defs []registry.DefSpan) (registry.UnrecordedMentions, error) {
	return u.UnrecordedUses(ctx, run, name, kind, lang, defs)
}

// TestAUseCheckThatCouldNotFinishIsNotAPass: a field whose text was not all
// read is said to be unchecked. Silence would be read as a complete list.
func TestAUseCheckThatCouldNotFinishIsNotAPass(t *testing.T) {
	clean := registry.UnrecordedMentions{Known: true, Complete: true}
	for name, tc := range map[string]struct {
		reg       useText
		kind      string
		unchecked bool
		asked     int
	}{
		"all read, nothing found":  {useText{defs: 1, found: clean}, "field", false, 1},
		"out of time":              {useText{defs: 1, slow: true}, "field", true, 1},
		"in too many files":        {useText{defs: 1}, "constant", true, 1},
		"defined too many times":   {useText{defs: maxNameDefs, found: clean}, "variable", true, 0},
		"a function is not a name": {useText{defs: 1, slow: true}, "function", false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			asked := 0
			tc.reg.asked = &asked
			got, err := Deps{Registry: tc.reg}.SymbolUse(context.Background(), 1, Target{SymbolID: 1, Name: "Limit", Kind: tc.kind}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if (got.Unchecked != "") != tc.unchecked || got.Any() != tc.unchecked || asked != tc.asked {
				t.Errorf("unchecked %q, any %v, asked %d times; want unchecked %v and %d", got.Unchecked, got.Any(), asked, tc.unchecked, tc.asked)
			}
			if tc.unchecked && !strings.Contains(got.Lead(), "uses of it may be missing") {
				t.Errorf("lead = %q", got.Lead())
			}
		})
	}
}
