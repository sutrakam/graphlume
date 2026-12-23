package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// destructuredFixture is the Vue RealWorld shape: src/store/user.ts defines
// useUserStore (line 11) and, inside its setup function, updateUser (line
// 15); src/other.ts has an updateUser of its own. src/pages/Login.vue writes
// `import { useUserStore } from 'src/store/user'`, `const { updateUser } =
// useUserStore()` on line 77 and `updateUser(u)` on line 89.
func destructuredFixture(withMember bool) (map[string][]registry.SymbolIndexEntry, registry.FileRefs) {
	store := def(1, "constant", "src/store/user.ts", "useUserStore", 1)
	store.Line = 11
	entries := []registry.SymbolIndexEntry{store}
	if withMember {
		member := def(2, "function", "src/store/user.ts", "updateUser", 1)
		member.Line = 15
		entries = append(entries, member)
	}
	other := def(3, "function", "src/other.ts", "updateUser", 2)
	other.Line = 1
	entries = append(entries, other)
	producer := registry.Reference{ID: 1, Name: "useUserStore", Kind: "reference.call", ReceiverKind: model.ReceiverBare, Line: 77, Col: 23}
	call := registry.Reference{ID: 2, Name: "updateUser", Kind: "reference.call.destructured.indirect", ReceiverKind: model.ReceiverBare,
		Line: 89, Col: 4, ValueLine: 77, ValueCol: 23}
	return index(entries...), registry.FileRefs{
		FileID: 10, Path: "src/pages/Login.vue", Language: "typescript",
		Imports: []registry.Import{{Path: "src/store/user", Alias: ".useUserStore"}},
		Symbols: within(99, "src/pages/Login.vue", "login"),
		Refs:    []registry.Reference{producer, call},
	}
}

func destructuredResolver(idx map[string][]registry.SymbolIndexEntry) *Resolver {
	return New(idx, Options{Layout: NewLayout([]string{"src/store/user.ts", "src/other.ts", "src/pages/Login.vue"}, nil)})
}

// The call of a destructured name binds, at medium, to the function of that
// name in the file of the call that produced the value; the namesake in
// another file is not taken.
func TestCallOfDestructuredMember(t *testing.T) {
	idx, fr := destructuredFixture(true)
	es, outs, st := resolveOne(t, destructuredResolver(idx), fr)
	got := edgesByLine(es)
	if got[77].dst != 1 {
		t.Fatalf("producer: got %+v, want useUserStore (1)", got[77])
	}
	if got[89].dst != 2 || got[89].confidence != model.ConfidenceMedium {
		t.Fatalf("updateUser(): got %+v, want a medium edge to the store's updateUser (2)", got[89])
	}
	if outs[2].Resolution != registry.ResolutionResolved || st.DestructuredMember != 1 {
		t.Fatalf("updateUser(): outcome %+v, stats %d", outs[2], st.DestructuredMember)
	}
}

// When the producer's file declares no function of the name, nothing is
// bound: not the namesake in another file, and not the producer's own
// returned function.
func TestCallOfDestructuredMemberNeedsTheProducersFile(t *testing.T) {
	idx, fr := destructuredFixture(false)
	es, outs, _ := resolveOne(t, destructuredResolver(idx), fr)
	if d := edgesByLine(es)[89].dst; d != 0 {
		t.Fatalf("updateUser(): bound to %d, want no edge", d)
	}
	if outs[2].Resolution == registry.ResolutionResolved {
		t.Fatalf("updateUser(): outcome %+v, want unresolved", outs[2])
	}
}

// `const userStore = useUserStore()` then `userStore.updateUser(u)`: the
// value kept whole is called like the destructured member, so the call binds,
// at medium, to the function of that name in the producer's file and not to
// the namesake in another file.
func TestCallOnValueBindsTheProducersMember(t *testing.T) {
	for _, withMember := range []bool{true, false} {
		idx, fr := destructuredFixture(withMember)
		fr.Path = "src/views/Settings.vue"
		fr.Refs[1] = registry.Reference{ID: 2, Name: "updateUser", Kind: "reference.call", ReceiverKind: model.ReceiverValue,
			Receiver: "userStore", Line: 89, Col: 4, ValueLine: 77, ValueCol: 23}
		es, _, st := resolveOne(t, destructuredResolver(idx), fr)
		got := edgesByLine(es)[89]
		if !withMember {
			if got.dst == 2 || got.dst == 3 && got.confidence.AtLeast(model.ConfidenceHigh) {
				t.Errorf("no member in the producer's file: got %+v", got)
			}
			continue
		}
		if got.dst != 2 || got.confidence != model.ConfidenceMedium || st.ProducerMember != 1 {
			t.Errorf("userStore.updateUser(): got %+v (stats %d), want a medium edge to the store's updateUser (2)", got, st.ProducerMember)
		}
	}
}
