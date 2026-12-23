package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func staticRef(id int64, name, recv string, line int, generic bool) registry.Reference {
	return registry.Reference{ID: id, Name: name, Kind: "reference.call", Receiver: recv,
		ReceiverKind: model.ReceiverName, Line: line, ArgCount: 0, ReceiverGeneric: generic}
}

func at(e registry.SymbolIndexEntry, line int) registry.SymbolIndexEntry { e.Line = line; return e }

// partialPolicy is a class declared in parts across feature folders, with a
// generic twin declared beside it in one of the files.
func partialPolicy() map[string][]registry.SymbolIndexEntry {
	gen := at(def(3, "class", "src/P/HandleSyntax.cs", "Policy", 11), 20)
	gen.Generic = true
	return index(
		at(def(1, "class", "src/P/Policy.cs", "Policy", 10), 1),
		at(def(2, "class", "src/P/HandleSyntax.cs", "Policy", 11), 1),
		at(def(4, "method", "src/P/HandleSyntax.cs", "Policy.Handle", 11), 5),
		gen,
		at(def(5, "method", "src/P/HandleSyntax.cs", "Policy.Handle", 11), 25),
		at(def(6, "class", "src/P/NoOp/NoOpSyntax.cs", "Policy", 12), 1),
		at(def(7, "method", "src/P/NoOp/NoOpSyntax.cs", "Policy.NoOp", 12), 4),
	)
}

// TestCSharpPartialClassAcrossDirectoriesBindsTheStaticMember: `Policy.NoOp()`
// on a partial class whose parts sit in several directories reaches the one
// part that declares NoOp, at medium.
func TestCSharpPartialClassAcrossDirectoriesBindsTheStaticMember(t *testing.T) {
	r := New(partialPolicy(), Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 20, Path: "test/Specs.cs", Language: "c_sharp",
		Symbols: within(99, "test/Specs.cs", "Specs.Run"),
		Refs: []registry.Reference{
			staticRef(1, "NoOp", "Policy", 5, false),
			staticRef(2, "Handle", "Policy", 6, false),
			staticRef(3, "Handle", "Policy", 7, true),
		},
	})
	got := edgesByLine(edges)
	if got[5].dst != 7 || got[5].confidence != model.ConfidenceMedium {
		t.Errorf("Policy.NoOp() bound as %+v, want 7 at medium", got[5])
	}
	if got[6].dst != 4 || got[6].confidence != model.ConfidenceMedium {
		t.Errorf("Policy.Handle() bound as %+v, want the non-generic Handle (4) at medium", got[6])
	}
	if got[7].dst != 5 {
		t.Errorf("Policy<int>.Handle() bound as %+v, want the generic Handle (5)", got[7])
	}
}

// TestCSharpPartialAcrossDirectoriesNeedsOneDirectoryOfMembers: a member
// declared under the name in two directories is two candidates, not one
// type's member, and stays unbound.
func TestCSharpPartialAcrossDirectoriesNeedsOneDirectoryOfMembers(t *testing.T) {
	idx := partialPolicy()
	idx["NoOp"] = append(idx["NoOp"], at(def(8, "method", "src/P/Policy.cs", "Policy.NoOp", 10), 3))
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 20, Path: "test/Specs.cs", Language: "c_sharp",
		Symbols: within(99, "test/Specs.cs", "Specs.Run"),
		Refs:    []registry.Reference{staticRef(1, "NoOp", "Policy", 5, false)},
	})
	if got := edgesByLine(edges); got[5].dst != 0 {
		t.Errorf("Policy.NoOp() bound as %+v, want unbound", got[5])
	}
}

// TestCSharpGenericTwinMembersInOneDirectory: with the parts in one directory
// the type is found as before, and the receiver's type arguments choose
// between the members of the twin classes declared in one file.
func TestCSharpGenericTwinMembersInOneDirectory(t *testing.T) {
	idx := partialPolicy()
	delete(idx, "NoOp")
	var pol []registry.SymbolIndexEntry
	for _, s := range idx["Policy"] {
		if s.FilePath != "src/P/NoOp/NoOpSyntax.cs" {
			pol = append(pol, s)
		}
	}
	idx["Policy"] = pol
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 20, Path: "test/Specs.cs", Language: "c_sharp",
		Symbols: within(99, "test/Specs.cs", "Specs.Run"),
		Refs: []registry.Reference{
			staticRef(1, "Handle", "Policy", 6, false),
			staticRef(2, "Handle", "Policy", 7, true),
		},
	})
	got := edgesByLine(edges)
	if got[6].dst != 4 || got[7].dst != 5 {
		t.Errorf("bound as %+v and %+v, want 4 and 5", got[6], got[7])
	}
}
