package pipeline

import (
	"fmt"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// checkEdit runs one before→after edit through the plain tier: equivalence,
// the superset, and for a body-only edit that nothing outside the edited file
// changed outcome (the property stable ids, README §4.1, will rely on).
func checkEdit(t *testing.T, key string, before, after map[string]string, edited string, bodyOnly bool) bool {
	t.Helper()
	inc := oracleFull(t, before, false)
	was := inc.outcomes()
	tr := &SelectionTrace{}
	inc.refreshTo(before, after, false, tr)
	full := oracleFull(t, after, false)
	ok := compareOracle(t, key, inc, full, registry.OracleOptions{})
	rep := supersetCheck(t, key, was, full.outcomes(), tr)
	if len(rep.Missing) > 0 {
		ok = false
	}
	if bodyOnly {
		var outside []string
		for _, p := range rep.Changed {
			if p != edited {
				outside = append(outside, p)
			}
		}
		if len(outside) > 0 {
			oracleFail(t, key+"/body-only", "a body-only edit to %s changed reference outcomes in %v", edited, outside)
			ok = false
		} else {
			oraclePass(t, key+"/body-only")
		}
	}
	return ok
}

// quietEdit is checkEdit without reporting, for the shrinker.
func quietEdit(t *testing.T, before, after map[string]string) bool {
	t.Helper()
	inc := oracleFull(t, before, false)
	was := inc.outcomes()
	tr := &SelectionTrace{}
	inc.refreshTo(before, after, false, tr)
	full := oracleFull(t, after, false)
	core, _ := registry.OracleSectionNames()
	for _, s := range inc.oracle(registry.OracleOptions{}).Diff(full.oracle(registry.OracleOptions{})) {
		if slices.Contains(core, s) {
			return false
		}
	}
	sel := tr.Selected()
	for _, p := range registry.ChangedReferenceFiles(was, full.outcomes()) {
		if !slices.Contains(sel, p) {
			return false
		}
	}
	return true
}

// shrinkModel reduces a failing model to the fewest classes, then the fewest
// methods, for which the same edit still fails, and logs both trees.
func shrinkModel(t *testing.T, key, class string, m jModel, target int) {
	t.Helper()
	fails := func(mm jModel) bool {
		b, a, _ := editCase(mm, class, target)
		return !quietEdit(t, b, a)
	}
	var ids []int
	for _, c := range m.Classes {
		if c.ID != target {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) > 0 {
		m = m.onlyClasses(ddmin(ids, func(s []int) bool { return fails(m.onlyClasses(s, target)) }), target)
	}
	targetMethod := m.class(target).Methods[0].ID
	var mids []int
	for _, c := range m.Classes {
		for _, mt := range c.Methods {
			if mt.ID != targetMethod {
				mids = append(mids, mt.ID)
			}
		}
	}
	if len(mids) > 0 {
		m = m.onlyMethods(ddmin(mids, func(s []int) bool { return fails(m.onlyMethods(s, targetMethod)) }), targetMethod)
	}
	b, a, _ := editCase(m, class, target)
	t.Logf("%s shrinks to %d classes:\n--- before\n%s--- after\n%s", key, len(m.Classes), dumpTree(b), dumpTree(a))
}

func TestOracleEditClasses(t *testing.T) {
	for _, class := range editClassNames {
		for seed := uint64(1); seed <= 3; seed++ {
			t.Run(fmt.Sprintf("%s/%d", class, seed), func(t *testing.T) {
				m, target, before, after, edited := makeEditCase(class, seed)
				key := "edit/" + class
				if !checkEdit(t, key, before, after, edited, class == "body-only") && target >= 0 && testing.Verbose() {
					shrinkModel(t, key, class, m, target)
				}
			})
		}
	}
}

func FuzzOracleEditClasses(f *testing.F) {
	for i := range editClassNames {
		f.Add(uint8(i), uint64(i+1))
	}
	f.Fuzz(func(t *testing.T, ci uint8, seed uint64) {
		class := editClassNames[int(ci)%len(editClassNames)]
		m, target, before, after, edited := makeEditCase(class, seed)
		key := "edit/" + class
		if !checkEdit(t, key, before, after, edited, class == "body-only") && target >= 0 {
			shrinkModel(t, key, class, m, target)
		}
	})
}
