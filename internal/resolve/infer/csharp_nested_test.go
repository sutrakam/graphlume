package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func newRef(id int64, name string, line int) registry.Reference {
	return registry.Reference{ID: id, Name: name, Kind: "reference.call.new", ReceiverKind: model.ReceiverBare, Line: line}
}

// TestCSharpSimpleNameSeesTheTypeNestedInTheEnclosingClass: test files declare
// a `Source` nested in each fixture class. `new Source()` written in fixture B
// constructs B.Source, not the A.Source declared earlier in the same file, and
// not a Source nested in some class of another file.
func TestCSharpSimpleNameSeesTheTypeNestedInTheEnclosingClass(t *testing.T) {
	idx := index(
		def(1, "class", "t/Mix.cs", "A", 10),
		def(2, "class", "t/Mix.cs", "A.Source", 10),
		def(3, "class", "t/Mix.cs", "B", 10),
		def(4, "class", "t/Mix.cs", "B.Source", 10),
		def(5, "class", "t/Other.cs", "Other", 11),
		def(6, "class", "t/Other.cs", "Other.Source", 11),
	)
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/Mix.cs", Language: "c_sharp",
		Symbols: within(99, "t/Mix.cs", "B.Run"),
		Refs:    []registry.Reference{newRef(1, "Source", 5)},
	})
	got := edgesByLine(edges)
	if got[5].dst != 4 {
		t.Errorf("new Source() in B bound as %+v, want B.Source (4)", got[5])
	}
}

// TestCSharpNestedTypeOfAnotherClassIsNotTheSimpleName: a private class nested
// in another test class is not what `new TestValidator()` names from outside
// it; the top-level TestValidator of the namespace is.
func TestCSharpNestedTypeOfAnotherClassIsNotTheSimpleName(t *testing.T) {
	idx := index(
		def(1, "class", "t/RulesetTests.cs", "RulesetTests", 11),
		def(2, "class", "t/RulesetTests.cs", "RulesetTests.TestValidator", 11),
		def(3, "class", "t/TestValidator.cs", "TestValidator", 12),
	)
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/EnumTests.cs", Language: "c_sharp",
		Symbols: within(99, "t/EnumTests.cs", "EnumTests.Run"),
		Refs:    []registry.Reference{newRef(1, "TestValidator", 5)},
	})
	got := edgesByLine(edges)
	if got[5].dst != 3 {
		t.Errorf("new TestValidator() bound as %+v, want the top-level TestValidator (3)", got[5])
	}
}

// TestCSharpGenericTwinKeepsTheNestingOfTheTypeFound: a directory holding a
// generic Source<T> somewhere and many non-generic nested Source classes does
// not make `new Source()` the first non-generic one in the directory: the twin
// has to be the same type, by qualified name.
func TestCSharpGenericTwinKeepsTheNestingOfTheTypeFound(t *testing.T) {
	gen := def(5, "class", "t/G.cs", "G.Source", 13)
	gen.Generic = true
	idx := index(
		def(1, "class", "t/A.cs", "A", 11),
		def(2, "class", "t/A.cs", "A.Source", 11),
		def(3, "class", "t/B.cs", "B", 10),
		def(4, "class", "t/B.cs", "B.Source", 10),
		def(6, "class", "t/G.cs", "G", 13),
		gen,
	)
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/B.cs", Language: "c_sharp",
		Symbols: within(99, "t/B.cs", "B.Run"),
		Refs:    []registry.Reference{newRef(1, "Source", 5)},
	})
	got := edgesByLine(edges)
	if got[5].dst != 4 {
		t.Errorf("new Source() in B bound as %+v, want B.Source (4)", got[5])
	}
}

// TestCSharpBareCallReachesOnlyTypesInScope: a bare call that the enclosing
// type and its ancestors do not declare is a static member of a type a
// `using static` names, or nothing in the repository. `Lambda(...)` under
// `using static System.Linq.Expressions.Expression` is not the extension method
// some other class declares, and `Other()` with no directive naming its class
// is not that class's method.
func TestCSharpBareCallReachesOnlyTypesInScope(t *testing.T) {
	idx := index(
		def(1, "class", "t/H.cs", "Helpers", 11),
		def(2, "method", "t/H.cs", "Helpers.Help", 11),
		def(3, "class", "t/H.cs", "Ext", 11),
		def(4, "method", "t/H.cs", "Ext.Lambda", 11),
		def(5, "method", "t/H.cs", "Ext.Other", 11),
		def(6, "class", "t/A.cs", "A", 10),
		def(7, "method", "t/A.Part.cs", "A.Partial", 12),
	)
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/A.cs", Language: "c_sharp",
		Symbols: within(99, "t/A.cs", "A.Run"),
		Imports: []registry.Import{{Path: "System.Linq.Expressions.Expression"}, {Path: "N.Helpers"}},
		Refs: []registry.Reference{
			callRef(1, "Lambda", model.ReceiverBare, "", 5),
			callRef(2, "Help", model.ReceiverBare, "", 6),
			callRef(3, "Other", model.ReceiverBare, "", 7),
			callRef(4, "Partial", model.ReceiverBare, "", 8),
		},
	})
	got := edgesByLine(edges)
	if b, ok := got[5]; ok {
		t.Errorf("Lambda() bound as %+v, want unbound", b)
	}
	if got[6].dst != 2 {
		t.Errorf("Help() bound as %+v, want Helpers.Help (2)", got[6])
	}
	if b, ok := got[7]; ok {
		t.Errorf("Other() bound as %+v, want unbound", b)
	}
	if got[8].dst != 7 {
		t.Errorf("Partial() bound as %+v, want A.Partial (7) of the partial class", got[8])
	}
}

// TestCSharpUnknownReceiverReachesNoStaticOrForeignPrivateMember: with the
// receiver's type unknown, `destinationType.GetElementType()` is not the static
// helper ReflectionHelper.GetElementType(Type), which is called through its
// class; `t.GetFields(...)` is not a private method of another class; and a
// bare `Lambda(...)` under `using static` of the class declaring an extension
// method Lambda is not that extension. An extension method itself is still
// what a call on a value reaches.
func TestCSharpUnknownReceiverReachesNoStaticOrForeignPrivateMember(t *testing.T) {
	static := def(2, "method", "t/R.cs", "ReflectionHelper.GetElementType", 11)
	static.Static = true
	private := def(4, "method", "t/D.cs", "TypeDetails.GetFields", 12)
	private.Private = true
	ext := def(6, "method", "t/E.cs", "ExpressionBuilder.Lambda", 13)
	ext.Static, ext.Extension = true, true
	ext2 := def(7, "method", "t/E.cs", "ExpressionBuilder.ShouldBe", 13)
	ext2.Static, ext2.Extension = true, true
	idx := index(
		def(1, "class", "t/R.cs", "ReflectionHelper", 11),
		static,
		def(3, "class", "t/D.cs", "TypeDetails", 12),
		private,
		def(5, "class", "t/E.cs", "ExpressionBuilder", 13),
		ext, ext2,
	)
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/M.cs", Language: "c_sharp",
		Symbols: within(99, "t/M.cs", "Mapper.Map"),
		Imports: []registry.Import{{Path: "N.ExpressionBuilder"}},
		Refs: []registry.Reference{
			callRef(1, "GetElementType", model.ReceiverValue, "destinationType", 5),
			callRef(2, "GetFields", model.ReceiverValue, "destinationType", 6),
			callRef(3, "Lambda", model.ReceiverBare, "", 7),
			callRef(4, "ShouldBe", model.ReceiverValue, "result", 8),
		},
	})
	got := edgesByLine(edges)
	for _, line := range []int{5, 6, 7} {
		if b, ok := got[line]; ok {
			t.Errorf("line %d bound as %+v, want unbound", line, b)
		}
	}
	if got[8].dst != 7 {
		t.Errorf("result.ShouldBe() bound as %+v, want the extension method (7)", got[8])
	}
}

// TestCSharpExtensionOnALibraryType: `new Action(...).ShouldThrowException<E>()`
// is a call on an Action, a type the repository does not declare; the
// repository's extension method on Action is what it reaches. An extension on
// another type, and a same-named instance method of a repository class, are not.
func TestCSharpExtensionOnALibraryType(t *testing.T) {
	ext := def(2, "method", "t/Assert.cs", "AssertionExtensions.ShouldThrowException", 11)
	ext.Static, ext.Extension, ext.ThisType = true, true, "Action"
	other := def(3, "method", "t/Assert.cs", "AssertionExtensions.ShouldBeEmpty", 11)
	other.Static, other.Extension, other.ThisType = true, true, "IEnumerable"
	idx := index(
		def(1, "class", "t/Assert.cs", "AssertionExtensions", 11),
		ext, other,
		def(4, "class", "t/Box.cs", "Box", 12),
		def(5, "method", "t/Box.cs", "Box.ShouldBeEmpty", 12),
	)
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/T.cs", Language: "c_sharp",
		Symbols: within(99, "t/T.cs", "Tests.Run"),
		Refs: []registry.Reference{
			callRef(1, "ShouldThrowException", model.ReceiverType, "Action", 5),
			callRef(2, "ShouldBeEmpty", model.ReceiverType, "Action", 6),
		},
	})
	got := edgesByLine(edges)
	if got[5].dst != 2 || got[5].confidence != model.ConfidenceHigh {
		t.Errorf("Action.ShouldThrowException() bound as %+v, want the extension (2) at high", got[5])
	}
	if b, ok := got[6]; ok {
		t.Errorf("Action.ShouldBeEmpty() bound as %+v, want unbound", b)
	}
}

// TestCSharpConditionalExtensionIsAPolyfill: an extension declared under `#if`
// on a library type fills in a method some target frameworks lack; the call
// is the library's on every other target, so it is not bound.
func TestCSharpConditionalExtensionIsAPolyfill(t *testing.T) {
	ext := def(2, "method", "t/Intro.cs", "IntrospectionExtensions.GetTypeInfo", 11)
	ext.Static, ext.Extension, ext.ThisType, ext.Conditional = true, true, "Type", true
	r := New(index(def(1, "class", "t/Intro.cs", "IntrospectionExtensions", 11), ext), Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/B.cs", Language: "c_sharp",
		Symbols: within(99, "t/B.cs", "Builder.Build"),
		Refs:    []registry.Reference{callRef(1, "GetTypeInfo", model.ReceiverType, "Type", 5)},
	})
	if b, ok := edgesByLine(edges)[5]; ok {
		t.Errorf("Type.GetTypeInfo() bound as %+v, want unbound", b)
	}
}

// TestCSharpObjectEqualsWithTwoArguments: `!Equals(left, right)` in an
// operator of a type whose Equals takes one argument is System.Object's static
// Equals(object, object), not the type's own.
func TestCSharpObjectEqualsWithTwoArguments(t *testing.T) {
	eq := def(2, "method", "t/Dto.cs", "Dto.Equals", 10)
	eq.ParamCount = model.Arity(2)
	r := New(index(def(1, "class", "t/Dto.cs", "Dto", 10), eq), Options{})
	two := callRef(1, "Equals", model.ReceiverBare, "", 5)
	two.ArgCount = model.Arity(3)
	one := callRef(2, "Equals", model.ReceiverBare, "", 6)
	one.ArgCount = model.Arity(2)
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/Dto.cs", Language: "c_sharp",
		Symbols: within(99, "t/Dto.cs", "Dto.op"),
		Refs:    []registry.Reference{two, one},
	})
	got := edgesByLine(edges)
	if b, ok := got[5]; ok {
		t.Errorf("Equals(a, b) bound as %+v, want unbound", b)
	}
	if got[6].dst != 2 {
		t.Errorf("Equals(a) bound as %+v, want Dto.Equals (2)", got[6])
	}
}

// TestCSharpObjectMemberOverloadOfALibraryType: `p.Name.Equals(x,
// StringComparison.Ordinal)` with the receiver taken for the repository's
// type Name, whose Equals takes one argument, is a string's Equals.
func TestCSharpObjectMemberOverloadOfALibraryType(t *testing.T) {
	eq := def(2, "method", "t/Token.cs", "Name.Equals", 10)
	eq.ParamCount = model.Arity(2)
	r := New(index(def(1, "class", "t/Token.cs", "Name", 10), eq), Options{})
	ref := callRef(1, "Equals", model.ReceiverType, "Name", 5)
	ref.ArgCount = model.Arity(3)
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 11, Path: "t/T.cs", Language: "c_sharp",
		Symbols: within(99, "t/T.cs", "Tests.Run"),
		Refs:    []registry.Reference{ref},
	})
	if b, ok := edgesByLine(edges)[5]; ok {
		t.Errorf("name.Equals(x, comparison) bound as %+v, want unbound", b)
	}
}

// TestCSharpExtensionOnClosedGenericLibraryType: `types.Add(type)` on a
// `List<Type>` is the library's own List.Add; the repository's extension
// `Add(this List<ValueTransformerConfiguration> ...)` is declared for one
// particular type argument, which the binding by the plain name List does not
// check, and the library type's own member of the name wins where the type
// arguments match nothing. Not claimed at high.
func TestCSharpExtensionOnClosedGenericLibraryType(t *testing.T) {
	ext := def(2, "method", "t/MemberMap.cs", "MemberMapExtensions.Add", 11)
	ext.Static, ext.Extension, ext.ThisType, ext.ThisClosed = true, true, "List", true
	open := def(3, "method", "t/Seq.cs", "SeqExtensions.Each", 12)
	open.Static, open.Extension, open.ThisType = true, true, "IEnumerable"
	r := New(index(
		def(1, "class", "t/MemberMap.cs", "MemberMapExtensions", 11), ext,
		def(4, "class", "t/Seq.cs", "SeqExtensions", 12), open,
	), Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/C.cs", Language: "c_sharp",
		Symbols: within(99, "t/C.cs", "Config.GetTypeInheritance"),
		Refs: []registry.Reference{
			callRef(1, "Add", model.ReceiverType, "List", 5),
			callRef(2, "Each", model.ReceiverType, "IEnumerable", 6),
		},
	})
	got := edgesByLine(edges)
	if b, ok := got[5]; ok && b.confidence.AtLeast(model.ConfidenceHigh) {
		t.Errorf("List.Add() bound as %+v, want below high", b)
	}
	if got[6].dst != 3 || got[6].confidence != model.ConfidenceHigh {
		t.Errorf("IEnumerable.Each() bound as %+v, want the open-generic extension (3) at high", got[6])
	}
}

// `number.Ordinalize(gender, culture)` on an int: Humanizer declares
// Ordinalize(this int), (this int, WordForm), (this int, GrammaticalGender,
// CultureInfo) and more. Written on the receiver, the call passes everything
// but `this`, so of the overloads only the three-parameter ones take its two
// arguments, and of them one has no default to fill in.
func TestCSharpExtensionCallOnTheReceiverPassesAllButThis(t *testing.T) {
	ord := func(id int64, line, min, max int) registry.SymbolIndexEntry {
		s := def(id, "method", "src/Ord.cs", "OrdinalizeExtensions.Ordinalize", 11)
		s.Static, s.Extension, s.ThisType, s.Line = true, true, "int", line
		s.ParamCount = model.RangeArity(min, max)
		return s
	}
	idx := index(
		def(1, "class", "src/Ord.cs", "OrdinalizeExtensions", 11),
		ord(2, 140, 0, 1), // (this int number)
		ord(3, 156, 1, 2), // (this int number, WordForm wordForm)
		ord(4, 229, 2, 3), // (this int number, GrammaticalGender gender, CultureInfo? culture)
	)
	ref := callRef(1, "Ordinalize", model.ReceiverType, "int", 5)
	ref.ArgCount = model.KnownArity(2)
	edges, _, _ := resolveOne(t, New(idx, Options{}), registry.FileRefs{
		FileID: 10, Path: "t/T.cs", Language: "c_sharp",
		Symbols: within(99, "t/T.cs", "Tests.Run"),
		Refs:    []registry.Reference{ref},
	})
	got := edgesByLine(edges)[5]
	if got.dst != 4 || got.confidence != model.ConfidenceHigh {
		t.Errorf("number.Ordinalize(gender, culture) bound as %+v, want the (this int, gender, culture) overload (4) at high", got)
	}
}

// TestCSharpExtensionOnARepositoryType: `todo.AsTodoItem()` on a Todo the
// repository declares, with `AsTodoItem(this Todo todo)` in a static class,
// reaches the extension: Todo declares no member of the name. A type that
// declares the member keeps it, as an instance member wins in C#.
func TestCSharpExtensionOnARepositoryType(t *testing.T) {
	ext := def(2, "method", "t/Todo.cs", "TodoMappingExtensions.AsTodoItem", 11)
	ext.Static, ext.Extension, ext.ThisType = true, true, "Todo"
	ext2 := def(6, "method", "t/Todo.cs", "TodoMappingExtensions.Describe", 11)
	ext2.Static, ext2.Extension, ext2.ThisType = true, true, "Note"
	idx := index(
		def(1, "class", "t/Todo.cs", "TodoMappingExtensions", 11),
		ext, ext2,
		def(3, "class", "t/Todo.cs", "Todo", 11),
		def(4, "class", "t/Note.cs", "Note", 12),
		def(5, "method", "t/Note.cs", "Note.Describe", 12),
	)
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 10, Path: "t/TodoApi.cs", Language: "c_sharp",
		Symbols: within(99, "t/TodoApi.cs", "TodoApi.MapTodos"),
		Refs: []registry.Reference{
			callRef(1, "AsTodoItem", model.ReceiverType, "Todo", 5),
			callRef(2, "Describe", model.ReceiverType, "Note", 6),
			callRef(3, "AsTodoItem", model.ReceiverType, "Note", 7),
		},
	})
	got := edgesByLine(edges)
	if got[5].dst != 2 || got[5].confidence != model.ConfidenceHigh {
		t.Errorf("todo.AsTodoItem() bound as %+v, want the extension (2) at high", got[5])
	}
	if got[6].dst != 5 {
		t.Errorf("note.Describe() bound as %+v, want Note's own member (5)", got[6])
	}
	if b, ok := got[7]; ok {
		t.Errorf("note.AsTodoItem() bound as %+v; the extension is on Todo, not Note", b)
	}
}
