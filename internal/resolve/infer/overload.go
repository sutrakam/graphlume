package infer

import (
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Several declarations under one name
//
// A language with overloads lets one type declare `get(Class)`, `get(Type)` and
// `get(String, String, String...)`. Knowing the type and the name then leaves a
// choice, and the first declaration in the file is not the answer to it: it was
// the callee 10 times in 30 on javapoet, 6 in 30 on serilog's `low` tier and 22
// of 30 `medium` edges wrong on moshi, where `toJson(JsonWriter, T)`,
// `toJson(T)` and `toJson(BufferedSink, T)` share a type.
//
// Swift alone also overloads by argument label, and there the labels narrow
// what the count leaves (narrowByArity, model/swiftlabels.go), as does which
// parameters can hold a trailing closure (model/swiftclosures.go).
//
// Rust overloads through trait impls, and there the argument's type decides
// where the source shows it (rustimpls.go).
//
// Two facts can narrow the choice, and both come from the parser: the number of
// arguments the call passes (Reference.ArgCount) and the number of parameters a
// definition declares (SymbolIndexEntry.ParamCount). Each is "unknown" for a
// language the parser has no count for and for a signature whose count is not a
// number (a variadic or defaulted one). So the rule is written against the
// data:
//
//   - a declaration is set aside only when BOTH counts are known and differ,
//     because only then is the call impossible for it;
//   - a count that is absent excludes nothing, which makes the whole rule a
//     no-op for a language whose counts are not recorded;
//   - exactly one declaration left is the callee, and the binding keeps the tier
//     of the rule that found the type;
//   - more than one left, or none, is a choice nothing here makes. The first
//     declaration is recorded, at `low` at most, and the reason says that the
//     name is overloaded and which declaration was taken.
//
// This is a filter on candidates, and the note above Resolver.ResolveFile
// explains why such filters were distrusted. This one is applied to the members
// of ONE type in ONE place, after the type is identified, so it can only change
// which of that type's own declarations is named and what tier the binding
// gets. It cannot make an ambiguous reference resolve, and it can only move a
// binding up a tier when the count leaves exactly one declaration.

// narrowByArity returns the declarations the call's argument count allows, in
// the order given. When the call's count is unknown nothing is excluded. Among
// those, Swift argument labels leave the ones they fit, or all where they fit
// none, and among those the ones that can take its trailing closures.
func narrowByArity(ref registry.Reference, group []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	counted := narrowByCount(ref, group)
	if !model.SwiftLabelsKnown(ref.TypeArgs) {
		return counted
	}
	var fit []registry.SymbolIndexEntry
	for _, c := range counted {
		if !labelsRuleOut(ref, c) {
			fit = append(fit, c)
		}
	}
	if len(fit) == 0 {
		return counted
	}
	// A trailing closure fills a parameter of any label, but only one that
	// can hold a function.
	var takes []registry.SymbolIndexEntry
	for _, c := range fit {
		if !closureRulesOut(ref, c) {
			takes = append(takes, c)
		}
	}
	if len(takes) == 0 {
		return fit
	}
	return takes
}

// closureRulesOut reports that no parameter a Swift call's trailing closures
// could fill can hold a function. Unlike a label it does not show that the
// callee is elsewhere (a type may be another module's typealias of a function
// type), so it only chooses among declarations.
func closureRulesOut(ref registry.Reference, c registry.SymbolIndexEntry) bool {
	return c.SwiftLabels != "" && c.SwiftHolds != "" && model.SwiftLabelsKnown(ref.TypeArgs) &&
		!model.SwiftClosuresFit(ref.TypeArgs, c.SwiftLabels, c.SwiftHolds)
}

// labelsRuleOut reports that a Swift call's argument labels cannot be those of
// a declaration. A side whose labels are not known rules nothing out.
func labelsRuleOut(ref registry.Reference, c registry.SymbolIndexEntry) bool {
	return c.SwiftLabels != "" && model.SwiftLabelsKnown(ref.TypeArgs) && !model.SwiftLabelsMatch(ref.TypeArgs, c.SwiftLabels)
}

// labelsFit reports that a Swift call's argument labels are known to be ones a
// declaration takes.
func labelsFit(ref registry.Reference, c registry.SymbolIndexEntry) bool {
	return c.SwiftLabels != "" && model.SwiftLabelsKnown(ref.TypeArgs) && model.SwiftLabelsMatch(ref.TypeArgs, c.SwiftLabels)
}

func narrowByCount(ref registry.Reference, group []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	if !ref.ArgCount.Known() {
		return group
	}
	out := make([]registry.SymbolIndexEntry, 0, len(group))
	for _, c := range group {
		if !c.ParamCount.Allows(ref.ArgCount.Count()) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// earliest is the first declaration by path and position (declaredBefore).
func earliest(group []registry.SymbolIndexEntry) registry.SymbolIndexEntry {
	first := group[0]
	for _, c := range group[1:] {
		if declaredBefore(c, first) {
			first = c
		}
	}
	return first
}

// overloadChoice is what choosing among the declarations of one name came to.
type overloadChoice struct {
	// first is the declaration the binding names.
	first registry.SymbolIndexEntry
	// chosen is true when the call identifies it: it is the only declaration,
	// or the only one the argument count allows.
	chosen bool
	// declared is how many declarations the group holds, and allowed how many
	// of them the call's argument count leaves possible.
	declared, allowed int
	// preferred is true when several declarations allow the count and first
	// is the only one taking it with no default or variable tail.
	preferred bool
	// differ is true where the language's declarations of one name are
	// different methods (CallTraits.Overloads). Where false, several of them
	// are one function and the first is the definition.
	differ bool
	// labelled is true when the call's argument labels were compared too.
	labelled bool
}

// notWithin moves a choice that is a guess off the declaration the call is
// written in, onto another the argument count allows: an overload that calls
// its own name is far more often delegating to a sibling (`foo(a)` calling
// `foo(a, 0)` with a count the parser could not read, or a default argument)
// than recursing. A choice the count made, recursion included, stands.
func (o overloadChoice) notWithin(within int64, ref registry.Reference, group []registry.SymbolIndexEntry) overloadChoice {
	if o.chosen || !o.differ || within == 0 || o.first.ID != within {
		return o
	}
	pool := narrowByArity(ref, group)
	if len(pool) == 0 {
		pool = group
	}
	var others []registry.SymbolIndexEntry
	for _, s := range pool {
		if s.ID != within {
			others = append(others, s)
		}
	}
	if len(others) > 0 {
		o.first = earliest(others)
	}
	return o
}

// tier is the most a binding to an overload the call did not single out can
// claim: medium for the one taking the arguments as written, low for a guess.
func (o overloadChoice) tier() model.Confidence {
	if o.preferred {
		return model.ConfidenceMedium
	}
	return model.ConfidenceLow
}

// overloaded reports that the group holds several different methods and the
// call does not pick one.
func (o overloadChoice) overloaded() bool { return o.differ && !o.chosen && o.declared > 1 }

// chooseOverload picks the declaration a call to one type's member reaches.
func chooseOverload(ref registry.Reference, group []registry.SymbolIndexEntry) overloadChoice {
	o := overloadChoice{declared: len(group), differ: true}
	remaining := narrowByArity(ref, group)
	o.allowed = len(remaining)
	o.labelled = model.SwiftLabelsKnown(ref.TypeArgs)
	if len(remaining) > 0 && labelsRuleOut(ref, remaining[0]) {
		// narrowByArity keeps one the labels rule out only when they rule out
		// all: the callee is an overload that is not here.
		o.first, o.allowed = earliest(remaining), 0
		return o
	}
	if s, ok := byRustArguments(ref, remaining); ok {
		o.first, o.chosen = s, true
		return o
	}
	switch len(remaining) {
	case 1:
		o.first, o.chosen = remaining[0], true
	case 0:
		// Every declaration is impossible for the argument count. The data
		// contradict each other (a miscount, or a callee that is not here), and
		// nothing is excluded on the strength of that.
		o.first = earliest(group)
	default:
		// Several allow the count, the others only through a default value
		// or a variable tail. Java, Kotlin and C# all pick the declaration
		// that takes the arguments as written before one that needs them
		// filled in or gathered, so a single exact match is the callee. A
		// declaration whose parameters were not counted at all could be
		// anything, and leaves the choice open.
		//
		// Still a choice, though: what the arguments' types and names would
		// decide is not known here, and on okio `ByteString.of(a, b, c)` is
		// the vararg `of`, not `of(array, offset, byteCount)`. So the binding
		// is medium (tier), not the high of a count that leaves one.
		if headerAndBody(remaining) {
			o.first, o.chosen = earliest(remaining), true
			return o
		}
		if exact := exactArity(ref, remaining); len(exact) == 1 && allCounted(remaining) {
			o.first, o.preferred = exact[0], true
			return o
		}
		o.first = earliest(remaining)
	}
	return o
}

// headerAndBody reports that the two declarations left are one Pascal routine,
// which is written twice: its header in the interface or the class, and its
// body in the implementation. Two that take different counts are overloads.
func headerAndBody(group []registry.SymbolIndexEntry) bool {
	return len(group) == 2 && group[0].Language == "pascal" && group[1].Language == "pascal" &&
		group[0].FilePath == group[1].FilePath && group[0].FQN == group[1].FQN &&
		group[0].ParamCount == group[1].ParamCount
}

// allCounted reports that every declaration of group states a count or a
// range of counts.
func allCounted(group []registry.SymbolIndexEntry) bool {
	for _, c := range group {
		if _, _, ok := c.ParamCount.Range(); !ok {
			return false
		}
	}
	return true
}

// exactArity is the declarations of group whose parameter count is the call's
// argument count exactly, needing no default or variable tail.
func exactArity(ref registry.Reference, group []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	if !ref.ArgCount.Known() {
		return nil
	}
	var out []registry.SymbolIndexEntry
	for _, c := range group {
		if c.ParamCount.Known() && c.ParamCount.Count() == ref.ArgCount.Count() {
			out = append(out, c)
		}
	}
	return out
}

// overloadedReason states what was taken and why it is a choice. The text up to
// the first comma is the rule's own, so precision can still be grouped by it.
func overloadedReason(rule, owner string, o overloadChoice) string {
	why := fmt.Sprintf("%d declarations of %s", o.declared, o.first.Name)
	count := "the argument count"
	if o.labelled {
		count += " and labels"
	}
	switch {
	case o.allowed == 0:
		why += ", none takes " + count
	case o.allowed < o.declared:
		why += fmt.Sprintf(", %d allow %s", o.allowed, count)
	}
	where := ""
	if owner != "" {
		where = " on " + owner
	}
	if o.preferred {
		return fmt.Sprintf("%s%s%s%s; the one taking them with no default or variable tail (%s) was taken", rule, overloadedMarker, why, where, o.first.FQN)
	}
	return fmt.Sprintf("%s%s%s%s; the first (%s) was taken", rule, overloadedMarker, why, where, o.first.FQN)
}

// overloadedMarker is the text overloadedReason puts after the rule.
const overloadedMarker = ", overloaded: "

// isOverloadedReason reports whether a binding's reason is one overloadedReason
// wrote: the binding named one of several overloads by choice.
func isOverloadedReason(reason string) bool { return strings.Contains(reason, overloadedMarker) }
