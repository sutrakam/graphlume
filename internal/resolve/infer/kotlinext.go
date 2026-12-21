package infer

import (
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Extension functions bound by the type they extend
//
// Kotlin declares `fun ProcessedArgument<T, T>.pair()` outside any type and
// calls it as a method: `argument().pair()`. The index now says what each
// extension extends (registry.KotlinExtension reads it from the signature), so
// where the receiver's type is known the call reaches the extension declared
// on that type, as it reaches a member: that is what the compiler resolves
// it to, and it is a statement of the source, not a convention. Without it
// the call had only the name to go by, and two `pair`s (one on
// ProcessedArgument, one on NullableOption) left it unbound.
//
// A type alias is the type it stands for: `option()` returns a RawOption,
// which is a NullableOption<String, String>, so `option().default(1)` reaches
// the `default` declared on NullableOption. The parser stores an alias's
// target as its return type (internal/parse/returns.go).
//
// Extensions declared on an ANCESTOR of the receiver's type are found by the
// ancestry pass (ancestorOwns), which asks the same question one level up at
// a time.

// ruleExtensionOnType is the reason an edge to an extension declared on the
// receiver's type carries.
const ruleExtensionOnType = "an extension function declared on the receiver's type"

// maxAliasHops bounds how many aliases of aliases are followed.
const maxAliasHops = 4

// bindExtension binds a call on a value of type t to the extension function of
// the call's name declared on t, or on the type t is an alias of. ok is false
// where none is declared, or where several are declared in different places
// and nothing chooses between them.
func (c call) bindExtension(t typeRef, rule string) (decision, bool) {
	if !c.spec.Calls.ExtensionCalls {
		return decision{}, false
	}
	names := c.aliasChain(t.name)
	for hop, name := range names {
		var group []registry.SymbolIndexEntry
		for _, s := range c.cands {
			if s.Extends != name || !isCallableKind(s.Kind) {
				continue
			}
			if _, member := memberOwner(s); member && !c.insideOwner(s) {
				// `class K { fun Foo.ext() }` is reached only inside K.
				continue
			}
			if _, local := localScope(s); local {
				continue
			}
			group = append(group, s)
		}
		if len(group) == 0 {
			continue
		}
		o, ok := oneDeclaration(c.spec, c.ref, group)
		if !ok {
			return decision{}, false
		}
		via := t.name
		if hop > 0 {
			via = t.name + ", an alias of " + name
		}
		reason := ruleExtensionOnType + " (" + via + ")"
		if rule != ruleStatedType && rule != "" {
			reason = rule + "; " + reason
		}
		confidence := model.ConfidenceHigh
		base := reason
		if !t.strong {
			confidence = c.spec.Calls.Measured.uniqueTypeName()
			reason += ", the only type of that name"
		}
		if o.overloaded() {
			// Which overload is a choice; the type they extend is what the
			// rule found, and stays with the decision (typeConf).
			d := bound(candidate{o.first, o.tier(), overloadedReason(base, name, o)})
			d.typeConf = confidence
			return d, true
		}
		return bound(candidate{o.first, confidence, reason}), true
	}
	return decision{}, false
}

// extensionOnOutsideType binds a call on a value whose stated type the
// repository does not declare (`id: String`, then `id.shout()`) to the
// repository's extension function declared on that type by name: `fun
// String.shout()`. A library type has no member the repository could declare,
// so an extension is the only thing of the repository's the call can reach.
// Before this the call was recorded as leaving the repository, and the same
// call on a receiver of no known type (`"a".shout()`) was bound by name: more
// was known and less was found. Overloads on the one type are a low choice;
// extensions of one name on that type declared in different places are not
// chosen between.
func (c call) extensionOnOutsideType(typeName string) (decision, bool) {
	if !c.spec.Calls.ExtensionCalls {
		return decision{}, false
	}
	var group []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if s.Extends != typeName || !isCallableKind(s.Kind) {
			continue
		}
		if _, member := memberOwner(s); member && !c.insideOwner(s) {
			continue
		}
		if _, local := localScope(s); local {
			continue
		}
		group = append(group, s)
	}
	o, ok := oneDeclaration(c.spec, c.ref, group)
	if !ok {
		return decision{}, false
	}
	reason := ruleExtensionOnType + " (" + typeName + ")"
	if o.overloaded() {
		return bound(candidate{o.first, o.tier(), overloadedReason(ruleExtensionOnType, typeName, o)}), true
	}
	return bound(candidate{o.first, model.ConfidenceHigh, reason}), true
}

// aliasChain is a type's name followed by the names of the types it is an
// alias of, in turn. An alias is one type of the name that states a target;
// two types of one name, or a target already seen, end the chain.
func (c call) aliasChain(name string) []string {
	chain := []string{name}
	if c.typesNamed == nil {
		return chain
	}
	for hop := 0; hop < maxAliasHops; hop++ {
		var target string
		types := 0
		for _, s := range c.typesNamed(name) {
			if !isTypeKind(s.Kind) || s.Language != c.spec.Name {
				continue
			}
			types++
			target = lastQualSegment(s.ReturnType)
		}
		if types != 1 || target == "" || containsString(chain, target) {
			return chain
		}
		chain = append(chain, target)
		name = target
	}
	return chain
}

// extendsAncestor reports whether a candidate is an extension function
// declared on the named type, for the ancestry pass: a free function, in a
// language whose functions extend types.
func extendsAncestor(spec LanguageSpec, ancestor string, s registry.SymbolIndexEntry) bool {
	if !spec.Calls.ExtensionCalls || s.Extends == "" || s.Extends != ancestor || !isCallableKind(s.Kind) {
		return false
	}
	if _, member := memberOwner(s); member {
		return false
	}
	_, local := localScope(s)
	return !local
}

// ancestorOverloads settles an ancestor level whose owners are all overloads
// of one function of one type: a name declared several times on one type in
// one file, as members (`registerOption(Option)` and
// `registerOption(GroupableOption)`) or as extensions (`subcommands(vararg T)`
// and `subcommands(Iterable<T>)`). The type is not in doubt, as with the
// overloads pass one binds on the receiver's own type; the argument count
// chooses one, and failing that the first is taken at low. Owners that are
// anything else stay a split the caller reports as ambiguous. Kotlin only,
// where extensions are found this way (ExtensionCalls).
func ancestorOverloads(d deferredRef, owners []registry.SymbolIndexEntry, ownerNames []string, depth int) (candidate, bool) {
	if !d.static || !d.spec.Calls.ExtensionCalls {
		return candidate{}, false
	}
	first := owners[0]
	for i, o := range owners {
		if ownerNames[i] != ownerNames[0] || o.FileID != first.FileID || o.Name != first.Name ||
			o.Extends != first.Extends || ownerQual(o) != ownerQual(first) {
			return candidate{}, false
		}
	}
	what := "defined on"
	if first.Extends != "" {
		what = "an extension function declared on"
	}
	choice := chooseOverload(registry.Reference{ArgCount: d.args, TypeArgs: d.typeArgs}, owners)
	reason := fmt.Sprintf("not defined on %s; %s %s, %d level(s) up its inheritance chain",
		d.receiver, what, ownerNames[0], depth)
	if choice.chosen {
		return candidate{entry: choice.first, confidence: inheritedConfidence(d, depth), reason: reason}, true
	}
	return candidate{entry: choice.first, confidence: choice.tier(), reason: overloadedReason(reason, ownerNames[0], choice)}, true
}

// provisionalProducer lets a call parked for the ancestry pass type the call
// chained on it, by what it would be bound to if its ancestors declare nothing
// of the name. `val x by argument().pair()` in the body of a class: the bare
// `argument()` is parked (an ancestor might declare a member argument), and
// `pair` is resolved before the drain, with no producer to type it by. Only
// where the fallback is a free function, which in Kotlin is an extension or a
// top-level function the file imports: what an ancestor would declare instead
// is a member, and a member of that name is rarer than the extension the
// fallback found. The chained call is no more confident than the fallback.
func (c call) provisionalProducer(fallback decision, has bool) {
	if !has || c.produced == nil || !c.spec.Calls.ExtensionCalls || fallback.verdict != verdictBound {
		return
	}
	if _, member := memberOwner(fallback.best.entry); member || !isCallableKind(fallback.best.entry.Kind) {
		return
	}
	key := [2]int{c.ref.Line, c.ref.Col}
	if _, ok := c.produced[key]; !ok {
		c.produced[key] = fallback.best
	}
}

// ruleReturnedReceiver is the reason an edge typed through an extension that
// returns its receiver carries.
const ruleReturnedReceiver = "declared on the type of the receiver the call before it returns"

// maxReceiverHops bounds how far back a chain of calls that each return their
// receiver is followed.
const maxReceiverHops = 8

// callOnReturnedReceiver binds a call on the value of an extension that returns
// its receiver: `C().withEnv().parse("")`. withEnv is declared `fun <T :
// CliktCommand> T.withEnv(): T`, so what it returns is a C, whatever C is, and
// parse is a member or an extension of C or of one of its ancestors. The type
// is that of the receiver withEnv was called on, followed back through every
// call of the chain that returns its receiver in turn, to a receiver whose
// type the source states (a construction or a stated type) or to a call that
// declares what it returns.
//
// The edge is no more confident than the weakest link. A member the type does
// not itself declare is asked of its ancestors, with that ceiling.
func (r *Resolver) callOnReturnedReceiver(c call, stats *Stats) (decision, bool) {
	t, ceiling, via, pending, ok := r.chainReceiverType(c, c.ref.ValueLine, c.ref.ValueCol)
	if !ok {
		return decision{}, false
	}
	via = ", from " + via
	if d, ok := c.bindMember(t, ruleReturnedReceiver); ok {
		if d.verdict != verdictBound {
			return decision{}, false
		}
		if len(pending) > 0 {
			// A link not yet bound may be bound to a member of its name that
			// returns something else; nothing here can wait for it.
			ceiling = weaker(ceiling, model.ConfidenceMedium)
		}
		d.best.confidence = weaker(d.best.confidence, ceiling)
		d.best.reason += via
		stats.ReturnTyped++
		return d, true
	}
	fallback := r.memberByName(c, model.ConfidenceLow, stats)
	d := r.inherit(c, t, false, fallback, stats)
	if d.verdict == verdictDeferred {
		last := &r.deferred[len(r.deferred)-1]
		last.ceiling, last.via, last.pending = ceiling, via+", which returns its receiver", pending
		return d, true
	}
	return decision{}, false
}

// returnsReceiver reports whether the call at (line, col) returns its own
// receiver: it was bound to an extension that does, or, where it is not bound
// yet (parked for the ancestry pass), every function of its name outside a
// type does, so whichever of them it is bound to, the value is its receiver.
// sure is false in that second case when some type also declares a member of
// the name: the receiver's type might reach that member instead, which may
// return anything.
func (c call) returnsReceiver(line, col int) (yes, sure bool) {
	if producer, ok := c.produced[[2]int{line, col}]; ok {
		return producer.entry.ReturnsReceiver, true
	}
	ref, ok := refAt(c.fr, line, col)
	if !ok || c.typesNamed == nil {
		return false, false
	}
	n, members := 0, 0
	for _, s := range c.typesNamed(ref.Name) {
		if !isCallableKind(s.Kind) || s.Language != c.spec.Name {
			continue
		}
		if _, member := memberOwner(s); member {
			members++
			continue
		}
		if !s.ReturnsReceiver {
			return false, false
		}
		n++
	}
	return n > 0, members == 0
}

// chainReceiverType is the type of what the call at (line, col) returns, where
// that call returns its own receiver: the receiver's type, read off the
// reference itself. ceiling is the weakest binding the answer rests on, and
// via names the call the receiver came from.
func (r *Resolver) chainReceiverType(c call, line, col int) (t typeRef, ceiling model.Confidence, via string, pending []int64, ok bool) {
	ceiling = model.ConfidenceHigh
	for hop := 0; hop < maxReceiverHops; hop++ {
		producer, bound := c.produced[[2]int{line, col}]
		if bound {
			ceiling = weaker(ceiling, producer.confidence)
		}
		yes, sure := c.returnsReceiver(line, col)
		if !sure {
			if ref, ok := refAt(c.fr, line, col); ok {
				pending = append(pending, ref.ID)
			}
		}
		if !yes {
			if !bound || producer.entry.ReturnType == "" || c.producerOverloadsDisagree(producer) {
				return typeRef{}, "", "", nil, false
			}
			t, ok := c.returnedType(producer.entry)
			return t, ceiling, via, pending, ok
		}
		ref, found := refAt(c.fr, line, col)
		if !found {
			return typeRef{}, "", "", nil, false
		}
		if via == "" {
			via = ref.Name
		}
		switch {
		case ref.ReceiverKind == model.ReceiverType:
			segs := receiverSegments(ref.Receiver)
			if len(segs) == 0 {
				return typeRef{}, "", "", nil, false
			}
			name := segs[len(segs)-1]
			if c.typesNamed != nil {
				c.typesNamed(name)
			}
			t, found, _ := r.typeNamed(c, name)
			return t, ceiling, via, pending, found
		case ref.ReceiverKind == model.ReceiverExpr && ref.ValueLine != 0:
			line, col = ref.ValueLine, ref.ValueCol
		default:
			return typeRef{}, "", "", nil, false
		}
	}
	return typeRef{}, "", "", nil, false
}

// refAt is the reference of a file at a position.
func refAt(fr registry.FileRefs, line, col int) (registry.Reference, bool) {
	for _, ref := range fr.Refs {
		if ref.Line == line && ref.Col == col {
			return ref, true
		}
	}
	return registry.Reference{}, false
}

// ruleExtensionReceiver is the reason an edge from a bare call in an extension
// function to what its receiver declares carries.
const ruleExtensionReceiver = "declared on the receiver of the extension function the call is written in"

// bareOnExtensionReceiver binds a bare call written in the body of an extension
// function to what the extension's receiver type declares: in `fun
// Context.registerCloseable() { callOnClose {} }` the receiver is `this`, and
// callOnClose is Context's. A member of the type comes first, then an
// extension declared on it (`fun Suspending.test(a: String) { test(listOf(a))
// }` reaches the test of the same receiver type, not one on another type).
//
// Only the receiver's own type is asked, and only where the call is in an
// extension and not in a member: a name the type does not declare goes on
// through the rules it took before, which is where an inherited member, a
// lambda's own receiver, or a top-level function is found.
func (r *Resolver) bareOnExtensionReceiver(c call) (decision, bool) {
	if !c.spec.Calls.ExtensionCalls || c.class != "" || c.within == 0 || c.typesNamed == nil {
		return decision{}, false
	}
	recv := c.extensionReceiverOfCaller()
	if recv == "" {
		return decision{}, false
	}
	c.typesNamed(recv)
	t, found, _ := r.typeNamed(c, recv)
	if !found {
		return decision{}, false
	}
	d, ok := c.bindMember(t, ruleExtensionReceiver)
	if !ok || d.verdict != verdictBound {
		return decision{}, false
	}
	return d, true
}

// extensionReceiverOfCaller is the type the definition a call is written in
// extends, or "": the caller is found among the definitions of its own name.
func (c call) extensionReceiverOfCaller() string {
	name := ""
	for _, s := range c.fr.Symbols {
		if s.ID == c.within {
			name = s.Name
			break
		}
	}
	if name == "" {
		return ""
	}
	for _, s := range c.typesNamed(name) {
		if s.ID == c.within {
			if _, member := memberOwner(s); member {
				return ""
			}
			return s.Extends
		}
	}
	return ""
}

// anyLocalScope reports whether a set holds a definition local to a function.
func anyLocalScope(cs []registry.SymbolIndexEntry) bool {
	for _, s := range cs {
		if _, local := localScope(s); local {
			return true
		}
	}
	return false
}

// returnsItsReceiver reports whether the call this one is made on returns its
// own receiver (returnsReceiver).
func (c call) returnsItsReceiver() bool {
	yes, _ := c.returnsReceiver(c.ref.ValueLine, c.ref.ValueCol)
	return yes
}

// aliasTarget is the type a Kotlin type alias stands for, identified from
// where the alias is declared, as a declared return type is (returnedType):
// the members a call on a NullableOption reaches are OptionWithValues's. The
// target's strength is the alias's: the alias names the target, and how well
// the call identified the alias is what is in question.
func (c call) aliasTarget(t typeRef) (typeRef, bool) {
	if !c.spec.Calls.ExtensionCalls || c.typesNamed == nil {
		return typeRef{}, false
	}
	var alias registry.SymbolIndexEntry
	n := 0
	for _, s := range c.typesNamed(t.name) {
		if isTypeKind(s.Kind) && s.Language == c.spec.Name {
			alias = s
			n++
		}
	}
	if n != 1 || alias.ReturnType == "" || alias.FileID != t.fileID {
		return typeRef{}, false
	}
	target, ok := c.returnedType(alias)
	if !ok || target.name == t.name {
		return typeRef{}, false
	}
	target.strong = target.strong && t.strong
	return target, true
}

// noteDrained records what the drain bound a reference to (Resolver.drained).
// A binding to one of several overloads is recorded at the confidence of the
// type it returns: where every overload of the name on that receiver type
// returns its receiver, which of them was meant does not change what the
// call returns, and that is all a call chained on it reads.
func (r *Resolver) noteDrained(refID int64, best candidate, cands []registry.SymbolIndexEntry) {
	if r.drained == nil {
		r.drained = map[int64]candidate{}
	}
	if best.entry.ReturnsReceiver && isOverloadedReason(best.reason) {
		same := true
		for _, s := range cands {
			if s.FileID == best.entry.FileID && s.Extends == best.entry.Extends && isCallableKind(s.Kind) && !s.ReturnsReceiver {
				same = false
			}
		}
		if same {
			best.confidence = model.ConfidenceHigh
		}
	}
	r.drained[refID] = best
}

// settlePending binds a parked chained call only where every parked call its
// receiver's type was read through was bound to an extension that returns its
// receiver, and no more confidently than the weakest of them.
func (r *Resolver) settlePending(d deferredRef, best candidate) (candidate, bool) {
	for _, id := range d.pending {
		got, ok := r.drained[id]
		if !ok || !got.entry.ReturnsReceiver {
			return candidate{}, false
		}
		best.confidence = weaker(best.confidence, got.confidence)
	}
	return best, true
}

// ruleNamedObject is the reason an edge to a member of a Kotlin object named
// by the receiver carries.
const ruleNamedObject = "declared on the object the receiver names"

// callOnKotlinObject binds `CommandLineParser.tokenize(argv)`: a call on a
// Kotlin `object`, whose members are qualified by its name. An index written
// before kotlin 7 holds the object as a variable, which no type rule finds;
// one written since holds it as a class flagged singleton, which the type
// rules find first (parse/memberkind.go). The object is identified as a type
// would be, from where the call is (the same file, an import of it, its
// package), and the call binds its member as a call on a type does. Nothing
// is claimed for a name no object of the repository has, or for an object
// that declares no member of the name.
func (r *Resolver) callOnKotlinObject(c call, name string) (decision, bool) {
	if !c.spec.Calls.ExtensionCalls || !capitalised(name) || c.typesNamed == nil {
		return decision{}, false
	}
	var objects []registry.SymbolIndexEntry
	for _, s := range c.typesNamed(name) {
		if isObject(s) && isModuleLevel(s) && s.Language == c.spec.Name {
			o := s
			o.Kind = string(model.KindClass) // identified as a type is, below
			objects = append(objects, o)
		}
	}
	if len(objects) == 0 {
		return decision{}, false
	}
	as := c
	as.symbols = map[string][]registry.SymbolIndexEntry{name: objects}
	t, found, _ := r.typeNamed(as, name)
	if !found {
		return decision{}, false
	}
	d, ok := c.bindMember(t, ruleNamedObject)
	if !ok || d.verdict != verdictBound {
		return decision{}, false
	}
	return d, true
}

// memberArityRulesOut reports whether a bare Kotlin call cannot be to any
// member of the given type of its name, because each declares a parameter
// count the parser read and none is the number of arguments the call passes.
// A count is not read where a parameter has a default or is a vararg, so a
// member that could take the call is never ruled out.
//
// `withIndent { ... }` in a test method itself named `withIndent()` passes a
// lambda to the library's `CodeBlock.Builder.withIndent(block)`; it does not
// recurse into the test, which takes nothing. A held-out project bound it to
// the test method at high.
func (c call) memberArityRulesOut(t typeRef) bool {
	if c.spec.Name != "kotlin" || !c.ref.ArgCount.Known() {
		return false
	}
	group, _ := membersOf(c.spec, t, c.cands)
	if len(group) == 0 {
		return false
	}
	for _, s := range group {
		if !isCallableKind(s.Kind) || s.ParamCount.Allows(c.ref.ArgCount.Count()) {
			return false
		}
	}
	return true
}

// # A bare call to an extension, found by its name
//
// `fun KoinTest.get()` is called as `get()` only where `this` is a KoinTest:
// in a class that is one, or in a lambda whose receiver is one. A bare call
// bound to an extension by its name alone (an import from its package, the
// same package) says nothing about which: `single { Service(get()) }` in a
// test class that is no KoinTest calls the `get` of the lambda's receiver,
// and a held-out project had five such calls bound at high to the extension.
//
// So the binding by name is a guess about `this` when some type in the
// repository declares a member of the name (the lambda's receiver may be that
// type, and its member is chosen over any extension), unless the type the
// call is written in, or one it is nested in, is the extended type. Where the call is
// in a class, its ancestors are asked first (inherit): an ancestor that is
// the extended type binds it as an inherited receiver, at that rule's tier.
// Otherwise the name's answer stands at medium.

// ruleExtensionUnknownThis is appended to a by-name binding to an extension
// whose receiver the call's enclosing type does not show.
const ruleExtensionUnknownThis = "; an extension function called with no receiver, and nothing shows that `this` there is a "

// capBareExtension caps a by-name binding of a bare Kotlin call to an
// extension function at medium, unless a type the call is written in is the
// extended type.
func (c call) capBareExtension(d decision) decision {
	if c.spec.Name != "kotlin" || d.verdict != verdictBound {
		return d
	}
	ext := d.best.entry.Extends
	if ext == "" || !d.best.confidence.AtLeast(model.ConfidenceHigh) {
		return d
	}
	for qual := c.thisType(); qual != ""; qual = outerQual(qual) {
		if lastQualSegment(qual) == ext {
			return d
		}
	}
	if !c.memberNamesake() {
		// No type here declares a member of the name, so whatever `this` is,
		// a member of it does not take the call from the extension.
		return d
	}
	d.best.confidence = model.ConfidenceMedium
	d.best.reason += ruleExtensionUnknownThis + ext
	return d
}

// bareExtensionByName is capBareExtension for a binding made before the
// enclosing type was looked at (importedBare): in a class, the ancestors are
// asked first.
func (r *Resolver) bareExtensionByName(c call, d decision, stats *Stats) decision {
	capped := c.capBareExtension(d)
	if capped.best.confidence == d.best.confidence && capped.best.reason == d.best.reason {
		return d
	}
	if qual := c.thisType(); qual != "" && c.spec.Calls.ImplicitSelf {
		// The ancestors are asked with the name's answer as it was, which is
		// what a call on this one's result reads meanwhile; if none of them is
		// the extended type, the capped answer is what is recorded.
		t := typeRef{name: lastQualSegment(qual), fileID: c.fr.FileID, filePath: c.fr.Path, qual: qual, strong: true}
		n := len(r.deferred)
		got := r.inherit(c, t, false, d, stats)
		if got.verdict == verdictDeferred && len(r.deferred) == n+1 {
			settled := capped.best
			r.deferred[n].settledFallback = &settled
			return got
		}
		if got.verdict == verdictBound && got.best.entry.ID == d.best.entry.ID && got.best.reason == d.best.reason {
			return capped
		}
		return got
	}
	return capped
}

// thisType is the qualified name of the type `this` is in the call's scope:
// the innermost type whose body holds the call, which may be a class declared
// inside a function (`fun check() { class G : Cmd() { val x by option() } }`)
// or a class whose body declares nothing but properties; failing a span, the
// enclosing class.
func (c call) thisType() string {
	innermost, start := "", -1
	prefix := c.fr.Path + ":"
	for _, s := range c.fr.Symbols {
		if !isTypeKind(s.Kind) || s.StartLine > c.ref.Line || s.EndLine < c.ref.Line || s.StartLine < start {
			continue
		}
		if qual, ok := strings.CutPrefix(s.FQN, prefix); ok {
			innermost, start = qual, s.StartLine
		}
	}
	if innermost != "" {
		return innermost
	}
	return c.class
}

// memberNamesake reports whether some type among the candidates declares a
// member of the call's name: the receiver of a lambda the call may be written
// in could be that type, and a member is chosen over an extension.
func (c call) memberNamesake() bool {
	for _, s := range c.cands {
		if _, isMember := memberOwner(s); isMember && isCallableKind(s.Kind) && s.Extends == "" {
			return true
		}
	}
	return false
}

// insideOwner reports whether the call is written inside the type that
// declares the member s, in the same file: a member extension
// (`class K { private fun Path.requireExist() }`) is in scope there.
func (c call) insideOwner(s registry.SymbolIndexEntry) bool {
	if s.FileID != c.fr.FileID {
		return false
	}
	owner := ownerQual(s)
	for qual := c.class; qual != ""; qual = outerQual(qual) {
		if qual == owner {
			return true
		}
	}
	return false
}
