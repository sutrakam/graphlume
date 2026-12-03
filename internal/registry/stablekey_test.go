package registry

import (
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func sym(kind model.EntityKind, name string, sl, el int, params int) model.Symbol {
	return model.Symbol{
		Kind: kind, Name: name, FQN: "a.go:" + name,
		Range:      model.Range{Start: model.Position{Line: sl}, End: model.Position{Line: el}},
		ParamCount: model.Arity(params + 1),
	}
}

func TestStableKeyOwnerChainFromContainment(t *testing.T) {
	syms := []model.Symbol{
		sym(model.KindClass, "Repo", 1, 20, -1),
		sym(model.KindMethod, "save", 2, 5, 1),
		sym(model.KindMethod, "save", 6, 9, 2),
		sym(model.KindFunction, "save", 30, 31, 1),
	}
	keys := StableKeys("a.go", syms)
	if !strings.Contains(keys[1], "class:Repo"+stableKeyPart+"method:save") {
		t.Errorf("method key %q does not name its class", keys[1])
	}
	if strings.Contains(keys[3], "class:Repo") {
		t.Errorf("top-level function key %q names a class it is not in", keys[3])
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			t.Fatalf("duplicate key %q in %q", k, keys)
		}
		seen[k] = true
	}
}

func TestStableKeyIgnoresBodyEdits(t *testing.T) {
	before := []model.Symbol{sym(model.KindClass, "Repo", 1, 20, -1), sym(model.KindMethod, "save", 2, 5, 1)}
	after := []model.Symbol{sym(model.KindClass, "Repo", 1, 40, -1), sym(model.KindMethod, "save", 2, 25, 1)}
	if a, b := StableKeys("a.go", before), StableKeys("a.go", after); !reflect.DeepEqual(a, b) {
		t.Errorf("a body edit moved the keys: %q -> %q", a, b)
	}
}

func TestMatchSymbolsKeepsIdentityAcrossEditClasses(t *testing.T) {
	cls := sym(model.KindClass, "Repo", 1, 50, -1)
	cases := []struct {
		name           string
		old, cur       []model.Symbol
		pairs          [][2]int
		removed, added []int
	}{
		{
			name:  "body edit",
			old:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1)},
			cur:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 9, 1)},
			pairs: [][2]int{{0, 0}, {1, 1}},
		},
		{
			name:  "signature change keeps the id",
			old:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1)},
			cur:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 3)},
			pairs: [][2]int{{0, 0}, {1, 1}},
		},
		{
			name:  "reordered overloads keep their own ids",
			old:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1), sym(model.KindMethod, "save", 6, 9, 2)},
			cur:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 2), sym(model.KindMethod, "save", 6, 9, 1)},
			pairs: [][2]int{{0, 0}, {1, 2}, {2, 1}},
		},
		{
			name:  "an added overload re-ids nothing",
			old:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1)},
			cur:   []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1), sym(model.KindMethod, "save", 6, 9, 2)},
			pairs: [][2]int{{0, 0}, {1, 1}},
			added: []int{2},
		},
		{
			name:    "two signatures change at once: the group's leftovers are delete plus insert",
			old:     []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1), sym(model.KindMethod, "save", 6, 9, 2)},
			cur:     []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 3), sym(model.KindMethod, "save", 6, 9, 4)},
			pairs:   [][2]int{{0, 0}},
			removed: []int{1, 2},
			added:   []int{1, 2},
		},
		{
			name:    "rename",
			old:     []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1)},
			cur:     []model.Symbol{cls, sym(model.KindMethod, "store", 2, 5, 1)},
			pairs:   [][2]int{{0, 0}},
			removed: []int{1},
			added:   []int{1},
		},
		{
			name:    "moved to another class",
			old:     []model.Symbol{cls, sym(model.KindMethod, "save", 2, 5, 1), sym(model.KindClass, "Other", 60, 70, -1)},
			cur:     []model.Symbol{cls, sym(model.KindClass, "Other", 60, 70, -1), sym(model.KindMethod, "save", 61, 65, 1)},
			pairs:   [][2]int{{0, 0}, {2, 1}},
			removed: []int{1},
			added:   []int{2},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := MatchSymbols("a.go", tc.old, tc.cur)
			if !reflect.DeepEqual(m.Pairs, tc.pairs) || !reflect.DeepEqual(m.Removed, tc.removed) || !reflect.DeepEqual(m.Added, tc.added) {
				t.Errorf("MatchSymbols = pairs %v removed %v added %v; want pairs %v removed %v added %v",
					m.Pairs, m.Removed, m.Added, tc.pairs, tc.removed, tc.added)
			}
		})
	}
}
