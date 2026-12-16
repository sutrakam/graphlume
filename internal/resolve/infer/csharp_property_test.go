package infer

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestCSharpCallOnAStaticPropertyIsOnItsStatedType: `Parser.Default.Parse()`
// and `HeadingInfo.Default.ToString()` read a property of a type, and the
// property states its type (internal/parse/returns.go records it as a
// return type), so the call is that type's member. commandline wrote both in
// its tests; neither was bound before, and ToString, which every object has,
// was ambiguous.
func TestCSharpCallOnAStaticPropertyIsOnItsStatedType(t *testing.T) {
	parser := def(1, "class", "src/Parser.cs", "Parser", 10)
	parserDefault := def(2, "field", "src/Parser.cs", "Parser.Default", 10)
	parserDefault.ReturnType = "Parser"
	parse := def(3, "method", "src/Parser.cs", "Parser.Parse", 10)
	heading := def(4, "class", "src/HeadingInfo.cs", "HeadingInfo", 11)
	headingDefault := def(5, "field", "src/HeadingInfo.cs", "HeadingInfo.Default", 11)
	headingDefault.ReturnType = "HeadingInfo"
	headingToString := def(6, "method", "src/HeadingInfo.cs", "HeadingInfo.ToString", 11)
	other := def(7, "class", "src/Other.cs", "Other", 12)
	otherToString := def(8, "method", "src/Other.cs", "Other.ToString", 12)
	// A property that states no type the parser could read says nothing.
	untyped := def(9, "class", "src/Untyped.cs", "Untyped", 13)
	untypedDefault := def(10, "field", "src/Untyped.cs", "Untyped.Default", 13)

	r := New(index(parser, parserDefault, parse, heading, headingDefault, headingToString,
		other, otherToString, untyped, untypedDefault), Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 20, Path: "src/Use.cs", Language: "c_sharp", Symbols: within(90, "src/Use.cs", "Use.Run"),
		Refs: []registry.Reference{
			callRef(1, "Parse", model.ReceiverPath, "Parser.Default", 5),
			callRef(2, "ToString", model.ReceiverPath, "HeadingInfo.Default", 6),
			callRef(3, "ToString", model.ReceiverPath, "Untyped.Default", 7),
		},
	})
	got := map[int]model.Edge{}
	for _, e := range edges {
		got[e.Evidence.Range.Start.Line] = e
	}
	for line, want := range map[int]int64{5: 3, 6: 6} {
		e, ok := got[line]
		if !ok || e.DstID != want || e.Confidence != model.ConfidenceHigh ||
			!strings.Contains(e.Evidence.Detail, ruleStaticProperty) {
			t.Errorf("line %d bound as %+v, want %d at high by %q", line, e, want, ruleStaticProperty)
		}
	}
	if e, ok := got[7]; ok {
		t.Errorf("a ToString on a property of no stated type is bound as %+v; two types declare it", e)
	}
}

// TestCSharpObjectMemberIsNotBoundByTheReceiversName: every C# value has
// Equals, so `value.Equals(x)` on an `object value` is not a call of the
// override on a class that happens to be called Value. commandline: all three
// such edges sampled were judged wrong.
func TestCSharpObjectMemberIsNotBoundByTheReceiversName(t *testing.T) {
	value := def(1, "class", "src/Token.cs", "Value", 10)
	valueEquals := def(2, "method", "src/Token.cs", "Value.Equals", 10)
	name := def(3, "class", "src/Token.cs", "Name", 10)
	nameEquals := def(4, "method", "src/Token.cs", "Name.Equals", 10)
	valueRender := def(5, "method", "src/Token.cs", "Value.Render", 10)
	nameRender := def(6, "method", "src/Token.cs", "Name.Render", 10)
	r := New(index(value, valueEquals, name, nameEquals, valueRender, nameRender), Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 20, Path: "src/Use.cs", Language: "c_sharp", Symbols: within(90, "src/Use.cs", "Use.Run"),
		Refs: []registry.Reference{
			callRef(1, "Equals", model.ReceiverValue, "value", 5),
			// The name is still evidence for a member only some types have.
			callRef(2, "Render", model.ReceiverValue, "value", 6),
		},
	})
	byLine := edgesByLine(edges)
	if b, ok := byLine[5]; ok {
		t.Errorf("value.Equals(x) bound as %+v by the receiver's name", b)
	}
	if b, ok := byLine[6]; !ok || b.dst != 5 {
		t.Errorf("value.Render() bound as %+v, want Value.Render by the receiver's name", b)
	}
}

// TestCSharpStaticPropertyInAnotherPartOfThePartialClass: `Pool.Shared.Get()`
// where Pool is a partial class written in two files of one directory, and
// the type lookup took the part that does not declare Shared.
func TestCSharpStaticPropertyInAnotherPartOfThePartialClass(t *testing.T) {
	partA := def(1, "class", "src/Pool.A.cs", "Pool", 10)
	partB := def(2, "class", "src/Pool.cs", "Pool", 11)
	shared := def(3, "field", "src/Pool.cs", "Pool.Shared", 11)
	shared.ReturnType = "Pool"
	get := def(4, "method", "src/Pool.cs", "Pool.Get", 11)
	other := def(5, "class", "src/Other.cs", "Other", 12)
	otherGet := def(6, "method", "src/Other.cs", "Other.Get", 12)
	r := New(index(partA, partB, shared, get, other, otherGet), Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 20, Path: "test/Use.cs", Language: "c_sharp", Symbols: within(90, "test/Use.cs", "Use.Run"),
		Refs: []registry.Reference{callRef(1, "Get", model.ReceiverPath, "Pool.Shared", 5)},
	})
	got := edgesByLine(edges)
	if got[5].dst != 4 {
		t.Errorf("Pool.Shared.Get() bound as %+v, want Pool.Get (4)", got[5])
	}
}
