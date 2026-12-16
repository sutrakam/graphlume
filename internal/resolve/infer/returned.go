package infer

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Receivers typed by what a call returns
//
// `order = repo.find(id); order.save()` states nothing about `order`, so
// `save` would be bound by its name alone. When `find` declares that it
// returns an Order, the language has already said what `order` holds. The
// parser records the two halves (migration 0001): on `save`, the
// position of the `find` call its receiver was initialised from, and on every
// definition the plain type it declares it returns. This file joins them.
//
// THE EDGE RESTS ON TWO BINDINGS: the producing call to its definition, and
// the method to the returned type. Either can be wrong, so the edge is never
// more confident than the weaker of the two, and since neither is a compiler
// fact it is never exact. A producer this pass did not bind (unresolved,
// ambiguous, parked for the ancestry pass, or below the minimum confidence)
// gives the consumer nothing, and the consumer is bound as it always was.
//
// WHAT IT DOES NOT DO.
//   - Chains (`repo.find(id).save()`): only a variable. The parser links a
//     variable to one call whose own receiver is not a call (producerOf), so
//     no binding here ever rests on more than two others.
//   - Inherited members: when the returned type does not itself declare the
//     method, the call falls back to the rules it went through before, rather
//     than being parked for the ancestry pass, whose answer would not carry
//     the producer's confidence.
//   - Override a stated type. A variable whose declaration states a type, or
//     constructs one, is a model.ReceiverType call and never comes here; the
//     parser links a call only to a variable that states nothing.
//   - Python, Kotlin, Scala, Dart and Go: see internal/parse/returns.go.

// ruleReturnedType is the reason an edge bound through a return type carries.
const ruleReturnedType = "declared on the type the call that assigned the receiver returns"

// producedBy is what one file's first pass bound each call to, by the position
// of the call's reference. Filled as references are bound, in the order the
// registry hands them over (by line, then column), which puts a producing call
// before every call on the variable it initialises.
type producedBy map[[2]int]candidate

// callReturned binds a call on a variable initialised from another call
// through the type that call's definition declares it returns. ok is false
// when no part of that is known, and the caller goes on as before.
func (r *Resolver) callReturned(c call, stats *Stats) (decision, bool) {
	if c.ref.ValueLine == 0 || c.produced == nil || c.typesNamed == nil {
		return decision{}, false
	}
	if c.spec.Calls.ExtensionCalls && c.returnsItsReceiver() {
		// Kotlin's `fun <T : X> T.withEnv(): T` returns what it was called on.
		return r.callOnReturnedReceiver(c, stats)
	}
	producer, ok := c.produced[[2]int{c.ref.ValueLine, c.ref.ValueCol}]
	if !ok {
		return decision{}, false
	}
	var t typeRef
	if c.spec.Name == "scala" && producer.entry.ReturnType == "" && producer.entry.Kind == "class" && c.ref.ReceiverKind == model.ReceiverExpr {
		// `proc(cmd).call()`: the producer constructs a class (a case class
		// called without `new`), so the call is made on an instance of it.
		// Scala only for now: the other languages that construct by a call
		// have not been measured with it.
		qual, _ := strings.CutPrefix(producer.entry.FQN, producer.entry.FilePath+":")
		t = typeRef{name: producer.entry.Name, fileID: producer.entry.FileID, filePath: producer.entry.FilePath, qual: qual, strong: true}
	} else {
		if producer.entry.ReturnType == "" || c.producerOverloadsDisagree(producer) {
			return decision{}, false
		}
		if t, ok = c.returnedType(producer.entry); !ok {
			return decision{}, false
		}
	}
	if !c.reassignmentsKeepType(t) {
		return decision{}, false
	}
	d, ok := c.bindMember(t, ruleReturnedType)
	if !ok || d.verdict != verdictBound {
		return decision{}, false
	}
	// What the receiver holds is as sure as the producer's binding, or, where
	// that binding took one of several overloads which all return this type,
	// as sure as the type those overloads are declared on.
	held := producer.confidence
	if tc, ok := c.producedOwner[[2]int{c.ref.ValueLine, c.ref.ValueCol}]; ok && isOverloadedReason(producer.reason) {
		held = tc
	}
	d.typeConf = weaker(d.ownerConfidence(), held)
	d.best.confidence = weaker(d.best.confidence, held)
	if d.best.confidence == model.ConfidenceExact {
		// Unreachable while both halves are heuristic; stated so that it stays so.
		d.best.confidence = model.ConfidenceHigh
	}
	if d.typeConf == model.ConfidenceExact {
		d.typeConf = model.ConfidenceHigh
	}
	d.best.reason += ", from " + producer.entry.Name
	stats.ReturnTyped++
	return d, true
}

// producerOverloadsDisagree reports whether the producing call was bound to
// one of several overloads that the call did not choose between (the binding's
// reason says so), and those overloads declare different return types.
// `find(String)` and `find(int)` returning Customer and Order leave the
// variable's type open, and the one taken first is wrong half the time.
//
// The overloads looked at are those oneDeclaration groups: one owner, in one
// directory. A type whose members may sit in several files (a C++ header and
// its source, C# partial classes) declares overloads in more than one.
func (c call) producerOverloadsDisagree(producer candidate) bool {
	if !isOverloadedReason(producer.reason) || c.typesNamed == nil {
		return false
	}
	owner := ownerQual(producer.entry)
	dir := path.Dir(producer.entry.FilePath)
	for _, s := range c.typesNamed(producer.entry.Name) {
		if s.ID != producer.entry.ID && path.Dir(s.FilePath) == dir &&
			ownerQual(s) == owner && s.ReturnType != producer.entry.ReturnType {
			return true
		}
	}
	return false
}

// reassignmentsKeepType reports whether every `x = x.f(...)` that assigns the
// variable back leaves it the type t. The parser keeps the producer of a local
// that is reassigned only that way (a different producer, a conditional, a
// loop-carried other variable all withdraw it), and flags those calls; they are
// the references of this file that name the same producing call. Each must
// bind to exactly one method f declared on t whose own declared return type is
// t. A method that returns another type, none the parser could read, or an
// overload set leaves the variable's type open, and the producer gives nothing.
func (c call) reassignmentsKeepType(t typeRef) bool {
	for _, r := range c.fr.Refs {
		if !r.Reassigns || r.ValueLine != c.ref.ValueLine || r.ValueCol != c.ref.ValueCol {
			continue
		}
		self := c
		self.ref = r
		self.cands = c.typesNamed(r.Name)
		d, ok := self.bindMember(t, ruleReturnedType)
		if !ok || d.verdict != verdictBound || isOverloadedReason(d.best.reason) {
			return false
		}
		got, ok := c.returnedType(d.best.entry)
		if !ok || got.fileID != t.fileID || got.qual != t.qual {
			return false
		}
	}
	return true
}

// returnedType identifies the type a definition declares it returns, from
// where the DEFINITION is: its own file first, then its package, then the one
// type of that name in the repository. The calling file's view is the wrong
// one; `Order` in the repository's file is whatever that file means by it.
// More than one type at the first level that has any is no answer.
func (c call) returnedType(def registry.SymbolIndexEntry) (typeRef, bool) {
	name := def.ReturnType
	if i := strings.LastIndexAny(name, ".:\\"); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		return typeRef{}, false
	}
	var inFile, inPackage, all []registry.SymbolIndexEntry
	pkg := c.spec.packageOf(def.FilePath)
	for _, s := range c.typesNamed(name) {
		if !isTypeKind(s.Kind) || !c.spec.canBind(s, model.EdgeReferences) {
			continue
		}
		all = append(all, s)
		switch {
		case s.FileID == def.FileID:
			inFile = append(inFile, s)
		case c.spec.packageOf(s.FilePath) == pkg:
			inPackage = append(inPackage, s)
		}
	}
	for i, group := range [][]registry.SymbolIndexEntry{inFile, inPackage, all} {
		if len(group) == 0 {
			continue
		}
		if c.spec.Name == "objc" {
			group = objcOneClass(group)
		}
		if len(group) > 1 {
			return typeRef{}, false
		}
		s := group[0]
		qual, _ := strings.CutPrefix(s.FQN, s.FilePath+":")
		// Strong only where the definition's own file or package holds the
		// type; one type of the name elsewhere is the weaker evidence
		// bindMember already knows how to weigh.
		return typeRef{name: name, fileID: s.FileID, filePath: s.FilePath, qual: qual, strong: i < 2}, true
	}
	return typeRef{}, false
}

// ruleStaticProperty is the reason an edge bound through a property's stated
// type carries.
const ruleStaticProperty = "declared on the type of the property the receiver reads"

// callOnStaticProperty binds `Parser.Default.ParseArguments(...)`: a call on
// a property of a type, read through the type's name. The property states its
// type as a method states what it returns (internal/parse/returns.go reads
// both), so the receiver holds a value of that type and the call is its
// member's.
//
// Only a receiver of two names, a type and a property it declares in the
// type's own file: `Parser` must be a type the call can see, and `Default`
// one property of it whose stated type is one type of the repository. Anything
// else is no answer and the call goes on through the rules it took before. A
// member the stated type does not itself declare is left to those rules too,
// as returned.go leaves an inherited one.
//
// The edge is no more confident than the weaker of the two bindings it rests
// on: the type the head names, and the member of the property's type.
func (r *Resolver) callOnStaticProperty(c call, segs []string) (decision, bool) {
	if len(segs) != 2 || c.typesNamed == nil || !c.spec.Calls.TypesAreCapitalised || !capitalised(segs[0]) {
		return decision{}, false
	}
	// The head is a receiver, not a name the file calls, so its definitions
	// may not have been fetched with the call's candidates; typesNamed adds
	// them to c.symbols, which typeNamed reads.
	c.typesNamed(segs[0])
	owner, found, _ := r.typeNamed(c, segs[0])
	if !found {
		return decision{}, false
	}
	// The property may be declared in any part of a type written in parts
	// (a C# partial class), which share the type's directory; the part the
	// type lookup took is only the first of them.
	var prop registry.SymbolIndexEntry
	n := 0
	for _, s := range c.typesNamed(segs[1]) {
		inPart := s.FileID == owner.fileID || (c.spec.Calls.OpenTypes && path.Dir(s.FilePath) == path.Dir(owner.filePath))
		if inPart && s.FQN == s.FilePath+":"+owner.qual+"."+segs[1] && s.Kind == string(model.KindField) {
			prop = s
			n++
		}
	}
	if n != 1 || prop.ReturnType == "" {
		return decision{}, false
	}
	t, ok := c.returnedType(prop)
	if !ok {
		return decision{}, false
	}
	d, ok := c.bindMember(t, ruleStaticProperty)
	if !ok || d.verdict != verdictBound {
		return decision{}, false
	}
	if !owner.strong {
		d.best.confidence = weaker(d.best.confidence, c.spec.Calls.Measured.uniqueTypeName())
	}
	if d.best.confidence == model.ConfidenceExact {
		d.best.confidence = model.ConfidenceHigh
	}
	d.best.reason += ", from " + segs[0] + "." + segs[1]
	return d, true
}
