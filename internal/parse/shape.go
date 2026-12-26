package parse

import (
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"

	ts "github.com/odvcencio/gotreesitter"
)

// # Call shapes — what stands before the dot, for every language
//
// A tags query reports that `New` is called on line 40. It does not report
// that the source wrote `errors.New(...)`, and a resolver that is not told
// binds the call to the package's own `New`, because the name matches and
// nothing says otherwise. Hand-checked on eight public projects
// (the 12 November 2026 measurement run) that was the largest source of wrong
// high-confidence edges in every language measured: about 170 standard-library
// calls bound to gin's own functions, 1,025 Java local variables bound to a
// helper method of the same name, 193 Rust delegations bound to themselves.
//
// This file states the shape of every call, in every language that has call
// references, without a query per language. Three facts make that possible.
//
// THE TAG CARRIES BOTH RANGES. A reference tag holds the range of the whole
// call expression and the range of the name it captured. Everything between
// the start of the call and the start of the name is the receiver, as written.
// So `reader.peek()` with the name `peek` has the receiver text `reader.`, and
// the same expression with the name `reader` — which the inferred tags queries
// also emit, because their patterns match any identifier under a call node —
// has no text before it and a `.` after it. The first is a call on `reader`.
// The second is not a call at all: it is the receiver, tagged. It is dropped,
// and it would otherwise be a third of all Java "call" references.
//
// THE RECEIVER IS CLASSIFIED BY ITS TEXT. An identifier is a name; identifiers
// joined by a member operator are a path; `this` and `self` are the enclosing
// instance; anything containing a call, an index or an operator is an
// expression with no name. None of that needs to know which grammar produced
// the text, so a grammar added later gets it without a line written for it.
//
// A DECLARED TYPE IS A FIELD CALLED `type`. Tree-sitter grammars name the type
// of a parameter, a variable or a field `type:` and the thing declared `name:`,
// `pattern:` or `declarator:`. One walk over the tree, reading those fields,
// yields what the source states about a variable's type in Go, Java, C#,
// TypeScript, Rust and C++ alike — and where a grammar spells it differently
// the variable simply stays a name, which is what it was before.
//
// The walk also qualifies definitions by what encloses them — `Context.Set`,
// `outer.<locals>.inner` — which is what pyscope.go does for Python. That is
// the precondition for binding `self.f()` to the enclosing type's `f` rather
// than to whichever `f` the file happens to contain.
//
// # What it refuses to infer
//
// The same things pyscope.go refuses, for the same reason. A variable has a
// type only where a declaration WRITES one, or constructs one outright
// (`x := &T{}`, `var q = new Queue()`), and only where the function binds that
// name once: a second declaration of the name anywhere in the function
// withdraws the claim. No return types, no flow, no generics.

// shapeMaxDepth bounds the walk's recursion, for pyMaxDepth's reason: the
// depth of a syntax tree follows the source's nesting, and the source is not
// ours. Past the bound a subtree's declarations are not read and its calls
// keep the shape their text gives them.
const shapeMaxDepth = 400

// shapeMaxReceiver bounds the receiver text that is examined at all. A longer
// one is a call chain spread over several lines, and is an expression.
const shapeMaxReceiver = 240

// callShape is what one call reference was made on.
type callShape struct {
	kind     string
	receiver string

	// notCall is true for a tagged identifier that is the receiver or a
	// qualifier of a call rather than its callee.
	notCall bool

	// indirect is true for a bare call whose callee is a local value — a
	// parameter, a variable — and so names no definition. See
	// IndirectCallSuffix.
	indirect bool

	// from is, for a call on a local value (model.ReceiverValue), the start
	// byte of the name of the call whose result initialised that value; 0 when
	// none. See producerOf.
	from uint32

	// member is true for an indirect call of a name destructured from a
	// call's result (`const { save } = useStore(); save()`): from names that
	// call, and the callee is the member of its result named like the local.
	// See DestructuredCallSuffix.
	member bool

	// reassigns is true for a call on a local value that is the whole right
	// side of an assignment back to that value (`x = x.f(a)`), where the value
	// still carries the call it was initialised from (from != 0). The resolver
	// keeps that producer only if f returns the type the producer's result has.
	reassigns bool

	// chain is true for a call on the value of another call (from names that
	// call): such a call is recorded at its own name, not at the start of the
	// expression, which every call of the chain shares. See chain.go.
	chain bool

	// typeArgs is, for a model.ReceiverType call on a variable, the generic
	// arguments of the type the source states for it. See Reference.TypeArgs.
	typeArgs string
}

// shapeFacts is everything the walk reports about one file.
type shapeFacts struct {
	// calls is keyed by the start byte of the name the tags query captured.
	calls map[uint32]callShape

	// quals holds the qualified name of each definition that is nested in
	// something, keyed the same way. A top-level definition is absent.
	quals map[uint32]string

	// within is, for a definition in an anonymous function that was given a
	// name (nameAnonymousScopes), what qualifies it: `<it>.<locals>.`. A
	// method written as `Foo.prototype.bar = ...` is Foo's by that text and
	// takes this in front, as Foo itself does.
	within map[uint32]string

	// producers is true when some call's shape names the call its receiver's
	// value came from (callShape.from).
	producers bool

	// links says, for a reference written with a name the file also declares in
	// some function or block, which of those declarations it means. Keyed as
	// calls is. See locals.go.
	links map[uint32]localLink

	// requires are the JavaScript declarations in functions and blocks that
	// hold a require (nestedRequires).
	requires []nestedRequire
}

type shScopeKind uint8

const (
	shFile shScopeKind = iota
	shClass
	shFunc
)

// shBinding is what a scope knows about one name: the type its one
// declaration states, or "" when it states none or the name is declared more
// than once with types that differ.
type shBinding struct {
	typ string

	// from is the start byte of the name of the one call whose result the
	// declaration assigns, when it states no type; 0 otherwise. Withdrawn, as
	// typ is, by a second declaration that disagrees. See producerOf.
	from uint32

	// args is the canonical generic argument list of the stated type, for a
	// language in typeArgLanguages; "" when unknown or when two declarations
	// disagree. argsSeen marks that one declaration has set it.
	args     string
	argsSeen bool

	// member is true when the name was destructured, under its own name,
	// from the result of the call from names (`const { save } = use()`):
	// it holds the member save of what that call returns, not the result.
	member bool

	// once is true for a module-level const assigned from the call from: no
	// other assignment can change what it holds. See declare.
	once bool
}

type shScope struct {
	parent int
	kind   shScopeKind

	// name is the class's or function's own name; "" for an anonymous
	// function, which is transparent to qualification.
	name string

	// nameStart is the start byte of the node that names this scope, so a
	// definition can tell the scope it IS from the scope it is IN.
	nameStart uint32
	hasName   bool

	// owner is the type a function belongs to when the syntax states it
	// outside the type's body: a Go method's receiver type.
	owner string

	decls map[string]shBinding

	// generics maps the type parameters a Rust function, impl or trait declares
	// to the trait that bounds each (shape_rust_bounds.go); nil elsewhere.
	generics map[string]string

	// fn is the function a scope is, when it has no name of its own, in the
	// languages that may give it one (nameAnonymousScopes); nil elsewhere.
	fn *ts.Node
}

type shWalker struct {
	lang     *ts.Language
	src      []byte
	language string

	scopes []shScope

	// want holds the name positions the tags query reported; scopeAt records
	// the scope each one was met in.
	want    map[uint32]struct{}
	scopeAt map[uint32]int

	// declared holds the name positions already bound, so a declaration and
	// the declarator nested in it bind the name once.
	declared map[uint32]struct{}

	// fields maps a class name to the declared types of its fields, so
	// `this.reader.peek()` can be read as a call on the reader's type.
	fields map[string]map[string]shBinding

	// flags caches what a node type's NAME says about it. The name is read
	// once per distinct node type in the grammar, not once per node.
	flags map[ts.Symbol]shFlags

	// callEnds maps the start byte of each call tag's name to its end byte,
	// for the languages whose return types are read (returns.go); nil for
	// the rest, which is what keeps producerOf from linking anything there.
	callEnds map[uint32]uint32

	// callStarts holds callEnds' keys in order.
	callStarts []uint32

	// callByRange maps the byte range of a call expression to the start of the
	// name it calls, in the languages whose chains are linked. See chain.go.
	callByRange map[[2]uint32]uint32

	// selfCalls holds the name start of each call that is the whole right side
	// of an assignment back to the variable it is called on: `x = x.f(a)`.
	// See reassigned.
	selfCalls map[uint32]struct{}

	// producerKeys holds, for each producing call producerOf accepted, the text
	// of its callee. Two declarations of one name whose producers are the same
	// callee (`let mut set = Set::empty();` written twice in a test) state the
	// same thing, and are not a disagreement.
	producerKeys map[uint32]string

	// zigLiterals maps the name start of a Zig decl-literal call
	// (`var eds: std.ArrayList(T) = try .initCapacity(a, n)`) to the type the
	// declaration states: the call is a member of that type.
	zigLiterals map[uint32]string

	// zigUnsure holds, per scope, the Zig names some declaration there gives
	// no type: blocks are not scopes here, so `const ty = f() orelse ...` in
	// one switch prong and `const ty: InternPool.Index = ...` in another are
	// one name of one function, and the stated type is not every ty's.
	zigUnsure map[int]map[string]bool

	// locals places the declarations made in functions and blocks; nil for a
	// language it does not read. declAt holds where the declaration each scope
	// keeps is written, for the names it places. See locals.go.
	locals *localTracker
	declAt map[scopedName]uint32

	// anonymous is true when some scope is a function with no name (shScope.fn).
	anonymous bool

	// clock is the time left to read the tree. See readclock.go.
	clock *readClock
}

type shFlags uint8

const (
	shMaybeClass shFlags = 1 << iota
	shMaybeFunc
	shMaybeDecl
	shIsField
	shAssign
)

// implicitThisLanguages are the languages in which a bare name inside a class
// may denote a member of that class: `reader.peek()` can be a call on the
// field `reader`. Elsewhere a field is reached only through `this` or `self`,
// and a bare name is a local, a parameter or something at file level.
var implicitThisLanguages = map[string]bool{
	"java": true, "c_sharp": true, "cpp": true, "kotlin": true, "scala": true,
	"swift": true, "dart": true, "groovy": true, "apex": true,
}

// callsNeverReachVariables are the languages in which `f(x)` cannot invoke a
// local variable named f. Java keeps methods and variables in separate
// namespaces — `JsonReader reader = reader(json)` calls the METHOD — and a
// Ruby local is invoked with `.call`, never with parentheses.
var callsNeverReachVariables = map[string]bool{"java": true, "ruby": true}

// returnedCallLanguages are the languages whose indirect call of a local
// carries the call that initialised the local (callShape.from), so that a
// local holding the function another function returns (`const use = make();
// use()`) can be followed to it. JavaScript and TypeScript, in which a
// factory returning a function it declares is an everyday shape.
var returnedCallLanguages = map[string]bool{"javascript": true, "typescript": true, "tsx": true}

// producerOnlyLanguages record, on a call made on a local, the call the local
// was assigned from, with no return type read for it: in Ruby the resolver
// reads that `f = File.open(path)` holds a core File, whatever each_line the
// repository defines (infer/shaped.go producedByBuiltin).
var producerOnlyLanguages = map[string]bool{"ruby": true}

// callConstructsLanguages are the languages that construct an object by
// calling its type with no keyword: `val q = Queue()`.
var callConstructsLanguages = map[string]bool{
	"kotlin": true, "swift": true, "dart": true, "scala": true,
}

// analyzeShapes walks one tree and reports the shape of each call and the
// qualified name of each nested definition. Nil for a nil tree; a walk that
// panics on a malformed tree returns what it had, which may be nothing.
func (p *genericParser) analyzeShapes(tree *ts.Tree, src []byte, tags []ts.Tag) (facts *shapeFacts) {
	if tree == nil || len(tags) == 0 {
		return nil
	}
	facts = &shapeFacts{
		calls:  make(map[uint32]callShape, len(tags)),
		quals:  make(map[uint32]string, 16),
		within: map[uint32]string{},
	}
	defer func() {
		// The walk reads a tree built from untrusted input; contain it exactly
		// as tagging and the import query are contained. The textual shapes
		// below do not depend on the walk, so they are computed regardless.
		if r := recover(); r != nil {
			RecoveredPanics.Add(1)
		}
	}()

	w := &shWalker{
		lang:     p.lang,
		src:      src,
		language: p.entry.Name,
		want:     make(map[uint32]struct{}, len(tags)),
		scopeAt:  make(map[uint32]int, len(tags)),
		declared: make(map[uint32]struct{}, 64),
		fields:   make(map[string]map[string]shBinding, 8),
		flags:    make(map[ts.Symbol]shFlags, 64),
		clock:    readClockOf(tree.RootNode()),
	}
	for _, tag := range tags {
		w.want[tag.NameRange.StartByte] = struct{}{}
	}
	if returnsTypes(w.language) || returnedCallLanguages[w.language] || producerOnlyLanguages[w.language] {
		w.callEnds = make(map[uint32]uint32, len(tags))
		for _, tag := range tags {
			if isCallTag(tag.Kind) {
				w.callEnds[tag.NameRange.StartByte] = tag.NameRange.EndByte
				w.callStarts = append(w.callStarts, tag.NameRange.StartByte)
			}
		}
		sort.Slice(w.callStarts, func(i, j int) bool { return w.callStarts[i] < w.callStarts[j] })
	}
	w.scopes = append(w.scopes, shScope{parent: -1, kind: shFile})

	// The textual half first: it cannot fail on a strange tree, and a call
	// whose scope the walk never reaches still has the shape its text gives.
	for _, tag := range tags {
		if !isCallTag(tag.Kind) {
			continue
		}
		facts.calls[tag.NameRange.StartByte] = w.textualShape(tag)
	}
	if w.locals = newLocalTracker(w, tags); w.locals != nil {
		for _, sh := range facts.calls {
			w.locals.used[sh.receiver] = true
		}
	}

	if w.language == "dart" {
		w.dartCascades(tree.RootNode(), facts)
	}
	w.visit(tree.RootNode(), 0, 0, "", 0, false)
	w.indexCallRanges(tags, facts)

	byRange := newDescIndex(tree.RootNode())
	for _, tag := range tags {
		if w.clock.out() {
			return facts
		}
		at := tag.NameRange.StartByte
		switch {
		case isCallTag(tag.Kind):
			facts.calls[at] = w.placeCall(tag, w.typedShape(facts.calls[at], w.scopeOf(at), tag.Name), facts)
			if sh := facts.calls[at]; sh.kind == model.ReceiverExpr && sh.from == 0 {
				if inner := w.chainOf(tag); inner != 0 {
					sh.from, sh.chain = inner, true
					facts.calls[at] = sh
				}
			} else if w.language == "kotlin" && sh.kind == model.ReceiverType && !sh.chain && w.chainOf(tag) != 0 {
				// `C().withEnv()`: typed by the construction it is made on, and
				// still a link of a chain, recorded at its own name as every
				// link is. At the start of the chain it shares its position
				// with `C()`, and the call made on it (`.parse()`) could not
				// name it apart from the construction (chain.go).
				sh.chain = true
				facts.calls[at] = sh
			}
			if facts.calls[at].from != 0 {
				facts.producers = true
				if _, self := w.selfCalls[at]; self {
					sh := facts.calls[at]
					sh.reassigns = true
					facts.calls[at] = sh
				}
			}
			if typ, ok := w.zigLiterals[at]; ok {
				facts.calls[at] = callShape{kind: model.ReceiverType, receiver: typ}
			}
			if w.language == "kotlin" && facts.calls[at].kind == model.ReceiverBare {
				sh := facts.calls[at]
				sh.receiver = w.kotlinLambdaReceiver(byRange.named(at, tag.NameRange.EndByte), w.scopeOf(at))
				facts.calls[at] = sh
			}
			if w.language == "fsharp" && facts.calls[at].kind == model.ReceiverName &&
				facts.calls[at].receiver == fsharpSelfName(byRange.named(at, tag.NameRange.EndByte), w.lang, src) {
				facts.calls[at] = callShape{kind: model.ReceiverSelf, receiver: facts.calls[at].receiver}
			}
			if w.language == "clojure" && facts.calls[at].kind == model.ReceiverBare &&
				clojureMethodHead(byRange.named(at, tag.NameRange.EndByte), w.lang, src) {
				facts.calls[at] = callShape{notCall: true}
			}
			if (w.language == "commonlisp" || w.language == "elisp") &&
				!lispCalls(byRange.named(at, tag.NameRange.EndByte), w.lang, src) {
				facts.calls[at] = callShape{notCall: true}
			}
			if shadowLanguages[p.entry.Name] && facts.calls[at].kind == model.ReceiverBare &&
				shadowedByLocal(p.entry.Name, byRange, p.lang, src, at, tag.NameRange.EndByte, tag.Name) {
				sh := facts.calls[at]
				sh.indirect = true
				facts.calls[at] = sh
			}
		case strings.HasPrefix(tag.Kind, "reference"):
			w.placeUse(tag, facts)
		}
	}
	if w.locals != nil {
		facts.requires = w.locals.requires
	}
	w.nameAnonymousScopes(tags, facts)
	for _, tag := range tags {
		if at := tag.NameRange.StartByte; strings.HasPrefix(tag.Kind, "definition") {
			scope := w.scopeOf(at)
			if q := w.qualifiedName(tag, scope); q != "" && q != tag.Name {
				facts.quals[at] = q
				if w.inNamedAnonymous(scope) {
					facts.within[at] = strings.TrimSuffix(q, tag.Name)
				}
			}
		}
	}
	if w.language == "rust" {
		w.linkRustChains(tree.RootNode(), tags, facts)
	}
	if w.language == "cpp" {
		w.qualifyUsingDeclared(tree.RootNode(), tags, facts)
	}
	w.adoptOrphans(tags, facts)
	return facts
}

// membersOnlyLanguages are the languages in which every method and field is
// declared inside a type.
var membersOnlyLanguages = map[string]bool{"java": true, "c_sharp": true}

// adoptOrphans gives a member that the tree shows outside any type the type
// declared before it.
//
// In Java and C# a method cannot stand outside a type, so one that does is a
// parse the grammar could not finish: a C# class body interrupted by `#if`
// directives is closed early in the tree, and the methods after the directive
// are left as siblings of their own class. On Newtonsoft.Json that was 671 of
// 4,545 methods, each of which then looked like a free function — reachable by
// a bare name from anywhere and owned by nothing, so `this.SetToken()` could
// not find it. The class a stray member follows in the source is the class it
// belongs to in every case but a nested type's remainder, and a member
// attributed to the outer type is a far smaller error than one attributed to
// none.
func (w *shWalker) adoptOrphans(tags []ts.Tag, facts *shapeFacts) {
	if !membersOnlyLanguages[w.language] {
		return
	}
	// Nearest preceding type, by position. Tags arrive grouped by pattern, not
	// in source order, so the types are collected first.
	type typeAt struct {
		at   uint32
		qual string
	}
	var types []typeAt
	for _, tag := range tags {
		switch kindFromTag(tag.Kind) {
		case model.KindClass, model.KindInterface:
			if !strings.HasPrefix(tag.Kind, "definition") {
				continue
			}
			at := tag.NameRange.StartByte
			qual := tag.Name
			if q, ok := facts.quals[at]; ok {
				qual = q
			}
			types = append(types, typeAt{at: at, qual: qual})
		}
	}
	if len(types) == 0 {
		return
	}
	for _, tag := range tags {
		if !strings.HasPrefix(tag.Kind, "definition") {
			continue
		}
		switch kindFromTag(tag.Kind) {
		case model.KindMethod, model.KindField, model.KindFunction:
		default:
			continue
		}
		at := tag.NameRange.StartByte
		if _, owned := facts.quals[at]; owned {
			continue
		}
		// types is in tag order; take the one that starts latest before at.
		owner, best := "", uint32(0)
		for _, t := range types {
			if t.at < at && t.at >= best {
				best, owner = t.at, t.qual
			}
		}
		if owner != "" {
			facts.quals[at] = owner + "." + tag.Name
		}
	}
}

// isCallTag reports whether a tag is a call reference.
func isCallTag(kind string) bool {
	return strings.HasPrefix(kind, "reference") && strings.Contains(kind, "call")
}

func (w *shWalker) scopeOf(at uint32) int {
	if s, ok := w.scopeAt[at]; ok {
		return s
	}
	return 0
}

// --- the textual shape ------------------------------------------------------

// memberOperators are what a language writes between a receiver and a member,
// longest first so `?.` is not read as `.` after a `?`.
var memberOperators = []string{"::", "?.", "&.", "!.", "->", "."}

// textualShape classifies a call from the source text around its name.
func (w *shWalker) textualShape(tag ts.Tag) callShape {
	start, nameStart, nameEnd, end := tag.Range.StartByte, tag.NameRange.StartByte, tag.NameRange.EndByte, tag.Range.EndByte
	if nameStart < start || nameEnd > end || int(end) > len(w.src) || nameEnd < nameStart {
		return callShape{kind: model.ReceiverExpr, receiver: model.OpaqueReceiver}
	}
	if w.language == "dart" && start == nameStart && end == nameEnd {
		// Dart's calls are tagged by name alone, because the grammar spreads one
		// call over sibling nodes with none that holds the receiver. See
		// dartCallShape.
		return dartCallShape(w.src, int(nameStart))
	}
	if w.language == "elixir" && start > 0 && w.src[start-1] == '@' {
		// `@spec ...`, `@derive [...]`, `@timeout 5_000`: a module attribute.
		return callShape{notCall: true}
	}
	if w.language == "elixir" && elixirClauseHead(w.src, int(start)) {
		// `total(c)` in `def total(c)` and in `@spec total(t) :: number` names
		// what is declared, not something called.
		return callShape{notCall: true}
	}
	if w.language == "julia" && juliaDefinitionHead(w.src[end:]) {
		// `f(x) = ...` declares f; the grammar reads its left side as a call.
		return callShape{notCall: true}
	}
	pre := strings.TrimSpace(string(w.src[start:nameStart]))
	post := w.src[nameEnd:end]
	if w.language == "swift" || w.language == "zig" {
		// `!a.ready()`: these grammars start the call at the operator before it.
		pre = strings.TrimLeft(pre, "!-~+& \t\r\n")
	}

	// A name followed by a member operator is a qualifier of the call, not its
	// callee: `reader` in `reader.peek()`, `messages` in `messages::errored()`.
	if followedByMember(post) {
		return callShape{notCall: true}
	}

	// A Lisp writes the call's own parenthesis before the callee. A parenthesis
	// that closes before the callee is not one: `(new Request('GET'))->send()`
	// is a call on the parenthesised construction.
	for strings.HasPrefix(pre, "(") && balancedEndQuoted(w.language, pre, 0) < 0 {
		pre = strings.TrimLeft(pre[1:], " \t\r\n")
	}
	if w.language == "php" {
		if shape, ok := phpQualifiedShape(pre, tag.Kind, string(w.src[nameStart:nameEnd])); ok {
			return shape
		}
	}
	if w.language == "clojure" {
		// `#(f %)` opens with a reader dispatch character as well.
		pre = strings.TrimLeft(pre, "#( \t\r\n")
		if strings.HasSuffix(pre, "/") {
			// `(money/zero)`: the namespace or its alias, before a slash. A slash
			// is a member operator nowhere else.
			return classifyReceiver(w.language, strings.TrimSpace(pre[:len(pre)-1]), "/")
		}
	}
	if pre == "" {
		return callShape{kind: model.ReceiverBare}
	}
	if w.language == "erlang" {
		// `m:f(x)`: the colon is not a member operator in any other language.
		return erlangShape(pre)
	}
	if w.language == "perl" {
		return perlShape(pre)
	}

	if w.language == "r" && strings.HasSuffix(pre, ":::") {
		// `pkg:::f()` reaches the same function as `pkg::f()`, unexported.
		pre = pre[:len(pre)-1]
	}
	op := ""
	for _, candidate := range memberOperators {
		if strings.HasSuffix(pre, candidate) {
			op = candidate
			break
		}
	}
	if w.language == "objc" && strings.HasPrefix(pre, "[") && !strings.Contains(pre, "(") {
		// A message send: the call node starts at the bracket and the receiver is
		// everything up to the selector. `[[Item alloc] init]` is the construction
		// of an Item, which states the receiver's type.
		return objcReceiver(strings.TrimSpace(pre[1:]))
	}
	if w.language == "powershell" && op != "" {
		// `[Acct]::Create(5)` is a call on the type Acct, `[System.IO.File]::Exists(p)`
		// on File: the brackets are a type literal, and a namespace in front of
		// the name says nothing about which type of that name.
		if recv := strings.TrimSpace(pre[:len(pre)-len(op)]); strings.HasPrefix(recv, "[") && strings.HasSuffix(recv, "]") {
			name := strings.TrimSpace(recv[1 : len(recv)-1])
			if i := strings.LastIndexByte(name, '.'); i >= 0 {
				name = name[i+1:]
			}
			if !isIdentifier(name) {
				return callShape{kind: model.ReceiverExpr, receiver: model.OpaqueReceiver}
			}
			return callShape{kind: model.ReceiverType, receiver: name}
		}
	}
	if op == "" && w.language == "r" && strings.HasSuffix(pre, "$") {
		// `obj$method(x)` and R6's `self$method(x)`. A lone `$` is not in
		// memberOperators because in a shell or in PHP it is a variable sigil.
		op = "$"
		if strings.ContainsAny(pre[:len(pre)-1], "$[(@") {
			// `a$b$f()`, `xs[[1]]$f()`: not a value that has a name.
			return callShape{kind: model.ReceiverExpr, receiver: model.OpaqueReceiver}
		}
	}
	if op == "" && w.language == "lua" && strings.HasSuffix(pre, ":") {
		// `obj:method(x)` passes obj as self. A lone colon is not in
		// memberOperators because in every other language it is a type
		// annotation or a label, not a way to reach a member.
		op = ":"
	}
	if op == "" || len(pre) > shapeMaxReceiver {
		return callShape{kind: model.ReceiverExpr, receiver: model.OpaqueReceiver}
	}
	return classifyReceiver(w.language, strings.TrimSpace(pre[:len(pre)-len(op)]), op)
}

// followedByMember reports whether the text after a name begins with a member
// operator, which makes the name a qualifier.
func followedByMember(post []byte) bool {
	i := 0
	for i < len(post) && (post[i] == ' ' || post[i] == '\t' || post[i] == '\r' || post[i] == '\n') {
		i++
	}
	rest := post[i:]
	switch {
	case len(rest) >= 2 && rest[0] == ':' && rest[1] == ':':
		// Rust's `f::<T>(x)` names its type arguments after the callee: the name
		// is the callee, not a qualifier, when the arguments are followed by the
		// call's own parenthesis.
		return !turbofishCall(rest[2:])
	case len(rest) >= 2 && rest[0] == '-' && rest[1] == '>':
		return true
	case len(rest) >= 2 && (rest[0] == '?' || rest[0] == '&' || rest[0] == '!') && rest[1] == '.':
		// `a?.b()`, `a&.b`, `a!.b()`. Not `a ? .5 : x`, which no call node
		// contains after its own callee.
		//
		// `a?.(x)` calls a itself, if it is there to call.
		return len(rest) < 3 || (rest[2] != '(' && (rest[2] < '0' || rest[2] > '9'))
	case len(rest) >= 1 && rest[0] == '.':
		// A range (`a..b`) and a float (`.5`) are not member access.
		return len(rest) < 2 || (rest[1] != '.' && (rest[1] < '0' || rest[1] > '9'))
	}
	return false
}

// selfTokens name the instance or type a call is written in.
var selfTokens = map[string]bool{"this": true, "self": true, "Self": true, "$this": true, "static": true}

// superTokens name the superclass.
var superTokens = map[string]bool{"super": true, "base": true, "parent": true}

// classifyReceiver turns receiver text and the operator that followed it into
// a shape.
func classifyReceiver(language, text, op string) callShape {
	opaque := callShape{kind: model.ReceiverExpr, receiver: model.OpaqueReceiver}

	// An object constructed where it is used states its own type:
	// `new GsonBuilder().create()`, `Client{}.Do()`, `Queue.new.push(x)`.
	if typ := constructedReceiver(language, text); typ != "" {
		return callShape{kind: model.ReceiverType, receiver: typ}
	}
	// `static_cast<T&>(x).m()`: a named cast states it too.
	if language == "cpp" {
		if typ := cppCastType(text); typ != "" {
			return callShape{kind: model.ReceiverType, receiver: typ}
		}
	}
	// `v.(*T).m()`: the assertion states the type, as a construction does.
	if language == "go" {
		if typ := goAssertedType(strings.TrimSpace(text)); typ != "" {
			return callShape{kind: model.ReceiverType, receiver: typ}
		}
	}

	// Type arguments first: they may hold spaces and commas that are not part
	// of the path (`HashMap::<K, V>`).
	text = compactReceiver(stripTypeArguments(text))
	if text == "" {
		return opaque
	}

	// `super().save()` and `super(C, self).save()`: the superclass, spelled as
	// a call.
	if strings.HasPrefix(text, "super(") && strings.HasSuffix(text, ")") &&
		!strings.ContainsAny(text[len("super("):len(text)-1], "()") {
		return callShape{kind: model.ReceiverSuper, receiver: "super"}
	}

	segments, scoped, ok := splitReceiver(text)
	if !ok {
		return opaque
	}
	if language == "php" || language == "powershell" {
		for i := range segments {
			segments[i] = strings.TrimPrefix(segments[i], "$")
		}
		text = strings.TrimPrefix(text, "$")
	}

	if len(segments) == 1 {
		head := segments[0]
		// In Rust `self::f()` and `super::f()` are module paths, not the
		// instance and not a superclass; `Self::f()` is the enclosing type.
		modulePath := language == "rust" && op == "::" && (head == "self" || head == "super" || head == "crate")
		switch {
		case modulePath:
			return callShape{kind: model.ReceiverScope, receiver: head}
		case selfTokens[head] || (language == "php" && head == "this"):
			return callShape{kind: model.ReceiverSelf, receiver: head}
		case superTokens[head] && (head != "parent" || language == "php") && (head != "base" || language == "c_sharp"):
			return callShape{kind: model.ReceiverSuper, receiver: head}
		case op == "::":
			return callShape{kind: model.ReceiverScope, receiver: head}
		default:
			return callShape{kind: model.ReceiverName, receiver: head}
		}
	}
	if op == "::" || (scoped && !strings.Contains(text, ".")) {
		return callShape{kind: model.ReceiverScope, receiver: text}
	}
	return callShape{kind: model.ReceiverPath, receiver: text}
}

// cppCasts are the C++ casts that name the type of their result.
var cppCasts = []string{"static_cast", "dynamic_cast", "reinterpret_cast", "const_cast"}

// cppCastType returns the type a receiver written as a named cast states,
// `static_cast<const Foo&>(x)` → Foo, or "" when the text is not one whole
// cast expression.
func cppCastType(text string) string {
	t := strings.TrimSpace(text)
	for strings.HasPrefix(t, "(") && strings.HasSuffix(t, ")") && balancedEndQuoted("cpp", t, 0) == len(t) {
		t = strings.TrimSpace(t[1 : len(t)-1])
	}
	for _, kw := range cppCasts {
		rest, ok := strings.CutPrefix(t, kw)
		if !ok {
			continue
		}
		rest = strings.TrimSpace(rest)
		if !strings.HasPrefix(rest, "<") {
			return ""
		}
		end := balancedEnd(rest, 0)
		if end < 0 {
			return ""
		}
		typ, tail := rest[1:end-1], strings.TrimSpace(rest[end:])
		if !strings.HasPrefix(tail, "(") || balancedEndQuoted("cpp", tail, 0) != len(tail) {
			return ""
		}
		// Template arguments are cut here: normalizeType reads some outer
		// names (Box, Rc) as another language's transparent wrappers.
		return normalizeType(stripTypeArguments(typ))
	}
	return ""
}

// literalConstructs are the languages in which `T{...}` is a value of type T.
var literalConstructs = map[string]bool{"go": true, "rust": true, "cpp": true}

// constructedReceiver returns the type of a receiver that is nothing but the
// construction of one object, or "". `new Foo().bar().baz()` constructs a Foo
// and then calls on something else, so only a receiver that ENDS with the
// construction qualifies.
func constructedReceiver(language, text string) string {
	t := strings.TrimSpace(text)
	for strings.HasPrefix(t, "(") && strings.HasSuffix(t, ")") && balancedEndQuoted(language, t, 0) == len(t) {
		t = strings.TrimSpace(t[1 : len(t)-1])
	}
	t = strings.TrimSpace(strings.TrimPrefix(t, "&"))
	switch {
	case strings.HasPrefix(t, "new ") && language != "ruby":
		rest := strings.TrimSpace(t[len("new "):])
		name := leadingTypeName(rest)
		if language == "php" {
			name = phpLeadingClassName(rest)
		}
		if name == "" {
			return ""
		}
		tail := strings.TrimSpace(rest[len(name):])
		if strings.HasPrefix(tail, "<") {
			end := balancedEnd(tail, 0)
			if end < 0 {
				return ""
			}
			tail = strings.TrimSpace(tail[end:])
		}
		if strings.HasPrefix(tail, "(") {
			// The arguments may hold strings, and a string may hold a bracket.
			end := balancedEndQuoted(language, tail, 0)
			if end < 0 {
				return ""
			}
			tail = strings.TrimSpace(tail[end:])
		}
		// An anonymous subclass body is still a value of the named type.
		if strings.HasPrefix(tail, "{") {
			end := balancedEnd(tail, 0)
			if end < 0 {
				return ""
			}
			tail = strings.TrimSpace(tail[end:])
		}
		if tail != "" {
			return ""
		}
		if language == "php" && strings.Contains(name, `\`) {
			return name
		}
		return normalizeType(name)
	case literalConstructs[language]:
		name := leadingTypeName(t)
		if name == "" || len(name) == len(t) {
			return ""
		}
		tail := strings.TrimSpace(t[len(name):])
		if !strings.HasPrefix(tail, "{") || balancedEnd(tail, 0) != len(tail) {
			return ""
		}
		return normalizeType(name)
	case language == "kotlin":
		// `Cmd().parse(x)`, `app.Cmd<T>(1).run()`: Kotlin writes a construction as
		// a call of the class, and a call of a capitalised name is one by the
		// language's own naming convention.
		name := leadingTypeName(t)
		if name == "" || len(name) == len(t) {
			return ""
		}
		if last := name[strings.LastIndexAny(name, ".:")+1:]; last == "" || last[0] < 'A' || last[0] > 'Z' {
			return ""
		}
		tail := strings.TrimSpace(t[len(name):])
		if strings.HasPrefix(tail, "<") {
			end := balancedEnd(tail, 0)
			if end < 0 {
				return ""
			}
			tail = strings.TrimSpace(tail[end:])
		}
		if !strings.HasPrefix(tail, "(") || balancedEnd(tail, 0) != len(tail) {
			return ""
		}
		return normalizeType(name)
	case language == "ruby":
		// `Queue.new`, `Rack::Mutex.new(arg)`.
		name := leadingTypeName(t)
		if !strings.HasSuffix(name, ".new") || name[0] < 'A' || name[0] > 'Z' {
			return ""
		}
		tail := strings.TrimSpace(t[len(name):])
		if tail != "" && (!strings.HasPrefix(tail, "(") || balancedEnd(tail, 0) != len(tail)) {
			return ""
		}
		return strings.TrimSuffix(name, ".new")
	}
	return ""
}

// balancedEnd returns the index just past the bracket that closes the one at
// text[at], or -1 when it is never closed. Quotes are not understood: a
// bracket inside a string literal makes the answer -1 or wrong, and the caller
// then treats the receiver as the expression it is.
func balancedEnd(text string, at int) int {
	if at >= len(text) {
		return -1
	}
	open := text[at]
	var shut byte
	switch open {
	case '(':
		shut = ')'
	case '{':
		shut = '}'
	case '<':
		shut = '>'
	case '[':
		shut = ']'
	default:
		return -1
	}
	depth := 0
	for i := at; i < len(text); i++ {
		switch text[i] {
		case '"', '\'', '`':
			return -1
		case open:
			depth++
		case shut:
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// compactReceiver removes the whitespace a chain may be laid out with and
// writes every member operator as `.`, keeping `::` as it is. It returns ""
// for text that holds whitespace anywhere else, which is two tokens and so an
// expression.
func compactReceiver(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			// Whitespace is layout only beside an operator.
			j := i
			for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\r' || text[j] == '\n') {
				j++
			}
			prevOp := b.Len() > 0 && isOperatorByte(b.String()[b.Len()-1])
			nextOp := j < len(text) && isOperatorByte(text[j])
			if !prevOp && !nextOp {
				return ""
			}
			i = j - 1
		case c == '-' && i+1 < len(text) && text[i+1] == '>':
			b.WriteByte('.')
			i++
		case (c == '?' || c == '&' || c == '!') && i+1 < len(text) && text[i+1] == '.':
			b.WriteByte('.')
			i++
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isOperatorByte(c byte) bool {
	return c == '.' || c == ':' || c == '>' || c == '-' || c == '?' || c == '&' || c == '!'
}

// stripTypeArguments removes generic arguments from a path: `Vec::<u8>`
// becomes `Vec`, `Foo<T>::Bar` becomes `Foo::Bar`. Text whose brackets do not
// balance is returned unchanged, and then fails to split.
func stripTypeArguments(text string) string {
	if !strings.ContainsRune(text, '<') {
		return text
	}
	var b strings.Builder
	depth := 0
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '<':
			depth++
			// `Vec::<u8>` writes the scope operator before the arguments.
			if depth == 1 && strings.HasSuffix(b.String(), "::") {
				s := b.String()
				b.Reset()
				b.WriteString(s[:len(s)-2])
			}
		case c == '>':
			depth--
			if depth < 0 {
				return text
			}
		case depth == 0:
			b.WriteByte(c)
		}
	}
	if depth != 0 {
		return text
	}
	return b.String()
}

// splitReceiver splits a receiver into identifiers, reporting whether any were
// joined by the scope operator. False for anything that is not a chain of
// identifiers.
func splitReceiver(text string) (segments []string, scoped, ok bool) {
	start := 0
	for i := 0; i <= len(text); i++ {
		atEnd := i == len(text)
		sepLen := 0
		if !atEnd {
			switch {
			case text[i] == ':' && i+1 < len(text) && text[i+1] == ':':
				sepLen = 2
			case text[i] == '.':
				sepLen = 1
			}
		}
		if !atEnd && sepLen == 0 {
			continue
		}
		seg := text[start:i]
		if !isIdentifier(seg) {
			return nil, false, false
		}
		segments = append(segments, seg)
		if sepLen == 2 {
			scoped = true
		}
		i += sepLen
		start = i
		if sepLen > 0 {
			i--
		}
	}
	return segments, scoped, len(segments) > 0
}

// isIdentifier reports whether text is one identifier, allowing the sigils a
// few languages put on a variable (`$x`, `@x`) and Ruby's `?` and `!`.
func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_', c >= 0x80:
		case c >= '0' && c <= '9':
			if i == 0 {
				return false
			}
		case c == '$':
		case c == '@':
			if i > 1 || (i == 1 && s[0] != '@') {
				return false
			}
		case c == '?', c == '!':
			if i != len(s)-1 || i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// --- the walk ---------------------------------------------------------------

func (w *shWalker) flagsOf(n *ts.Node) shFlags {
	sym := n.Symbol()
	if f, ok := w.flags[sym]; ok {
		return f
	}
	f := classifyNodeType(w.language, n.Type(w.lang))
	w.flags[sym] = f
	return f
}

// classifyNodeType reads what a node type's name says it might be. It only
// ever narrows the set of nodes whose fields are then examined; the fields
// decide.
func classifyNodeType(language, typ string) shFlags {
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(typ, p) {
				return true
			}
		}
		return false
	}
	var f shFlags
	if returnsTypes(language) && language != "php" && assignmentNodes[typ] {
		// An assignment to something already declared: see reassigned.
		return shAssign
	}
	if language == "solidity" && (typ == "contract_declaration" || typ == "library_declaration") {
		// A contract and a library are types, and their names do not say so
		// ("class", "interface" and "struct" are what this reads for the rest).
		// Without it a function written in one was a free function: no owner, so
		// `this.f()` and `Math.max()` had no type to be a member of.
		return shMaybeClass
	}
	// Scala's `val`/`var` and Kotlin's `val`/`var` are declarations, so a call on
	// the local they initialise can be linked to the call that produced it.
	if (language == "scala" && (typ == "val_definition" || typ == "var_definition")) ||
		(language == "kotlin" && (typ == "property_declaration" || typ == "parameter")) {
		return shMaybeDecl
	}
	if language == "kotlin" && typ == "class_parameter" {
		// `class A(private val repo: Repo)`: a property when it has val or var.
		return shMaybeDecl | shIsField
	}
	if language == "dart" && (typ == "declaration" || typ == "formal_parameter" || typ == "initialized_variable_definition") {
		return shMaybeDecl
	}
	if (language == "ruby" && typ == "assignment") || (language == "php" && typ == "assignment_expression") {
		// `order = Order.new` and `$order = new Order()` declare a local, but
		// neither grammar writes a declaration: the assignment is the first
		// mention. Gated to the two languages, because in the others an
		// assignment is not a declaration and `x = new Foo()` may well be a
		// field or a variable declared elsewhere.
		return shMaybeDecl
	}
	if writtenBindings[language][typ] {
		return shMaybeDecl
	}
	if language == "objc" && typ == "method_parameter" {
		// Its name says "method", which reads as a function; it is a declaration.
		return shMaybeDecl
	}
	if language == "c_sharp" && (typ == "local_function_statement" || typ == "constructor_declaration") {
		// A C# local function is a function whose grammar name says
		// statement, and a constructor one whose name holds "struct": read
		// as a type, the locals of a constructor were members of a type
		// named after the class, nested in it (`A.A.x`).
		return shMaybeFunc
	}
	switch {
	case has("identifier", "expression", "literal", "_body", "heritage", "clause",
		"modifier", "variant", "argument", "statement", "comment", "string"):
		// Never a scope and never a declaration — except the few declarations
		// some grammars call statements, handled below.
		if has("declaration_statement", "for_statement", "foreach_statement", "enhanced_for_statement", "for_in_statement") {
			f |= shMaybeDecl
		}
		if has("lambda_expression", "function_expression", "closure_expression", "arrow_function", "func_literal") {
			f |= shMaybeFunc
		}
		return f
	case typ == "type_spec", typ == "impl_item", typ == "object_declaration",
		typ == "object_definition" && language == "scala",
		typ == "module" && language == "ruby",
		// Dart's extension type: "_type" is what rules out a type annotation
		// below. Its members had no container, so two extension types'
		// `show` shared a name.
		typ == "extension_type_declaration" && language == "dart",
		// A Dart mixin's members were not named under it either: a mixin's
		// `walk` and a class's `walk` in one file shared a name.
		language == "dart" && isDartMixin(typ),
		has("class", "struct", "interface", "trait_", "enum", "record", "protocol", "extension") &&
			!has("_type", "constant", "member", "pattern", "_list", "parameter", "field"):
		f |= shMaybeClass
	case has("function", "method", "lambda", "closure", "constructor", "func_literal", "accessor") &&
		!has("call", "invocation", "_type", "signature", "reference", "pointer", "declarator"):
		f |= shMaybeFunc
	}
	if f == 0 && has("declarat", "parameter", "let_", "short_var", "var_spec", "field", "property",
		"range_clause", "binding", "catch", "resource") {
		f |= shMaybeDecl
		if has("field", "property") {
			f |= shIsField
		}
	}
	return f
}

// visit walks a subtree. scope is the innermost scope; hint carries a name
// for an anonymous function that is the value of a named declaration, so
// `const run = () => {...}` scopes what it defines under `run`.
func (w *shWalker) visit(n *ts.Node, scope, depth int, hint string, hintStart uint32, hasHint bool) {
	if n == nil || depth > shapeMaxDepth || w.clock.out() {
		return
	}
	if n.NamedChildCount() == 0 {
		if _, wanted := w.want[n.StartByte()]; wanted {
			if _, seen := w.scopeAt[n.StartByte()]; !seen {
				w.scopeAt[n.StartByte()] = scope
			}
		}
		return
	}
	if w.language == "cpp" && n.Type(w.lang) == "operator_cast" {
		// A conversion operator's name is this whole node, `operator bool()
		// const`, which has named children; its scope is the one it sits in.
		if _, wanted := w.want[n.StartByte()]; wanted {
			if _, seen := w.scopeAt[n.StartByte()]; !seen {
				w.scopeAt[n.StartByte()] = scope
			}
		}
	}

	if w.locals != nil {
		w.locals.visit(n)
	}

	flags := w.flagsOf(n)
	if typ := n.Type(w.lang); typedLoops[typ] && writtenBindings[w.language][typ] {
		// The loop's variable holds in the loop. A nameless function scope
		// takes no part in what a definition inside is called.
		scope = w.push(shScope{parent: scope, kind: shFunc})
	}
	if w.language == "dart" && n.Type(w.lang) == "function_body" {
		// Dart writes a function's signature and its body as siblings, so no
		// node has a `body` field to open a scope. The body is one: what is
		// declared in it is local, which is what lets a local carry the call it
		// was initialised from, and keeps it out of the class's fields.
		s := shScope{parent: scope, kind: shFunc}
		if name := w.dartBodyName(n); name != nil {
			s.name, s.nameStart, s.hasName = w.text(name), name.StartByte(), true
		} else {
			s.fn, w.anonymous = n, true
		}
		scope = w.push(s)
		w.declareDartParameters(n, scope)
	}
	switch {
	case flags&shMaybeClass != 0:
		if name, at, ok := w.classNameOf(n); ok {
			for _, outer := range w.rubyPathPrefix(n) {
				// `class Rake::NameSpace` is the NameSpace of Rake, as if written
				// inside `module Rake`: its members are Rake.NameSpace.x.
				scope = w.push(shScope{parent: scope, kind: shClass, name: outer, hasName: true})
			}
			scope = w.push(shScope{parent: scope, kind: shClass, name: name, nameStart: at, hasName: true, generics: w.genericsOf(n)})
		}
	case flags&shMaybeFunc != 0:
		if w.field(n, "body") != nil && !w.dartSigned(n) {
			s := shScope{parent: scope, kind: shFunc}
			if name := w.field(n, "name"); name != nil && name.NamedChildCount() == 0 {
				s.name, s.nameStart, s.hasName = w.text(name), name.StartByte(), true
			} else if hasHint {
				s.name, s.nameStart, s.hasName = hint, hintStart, true
			} else if namedAnonymous[w.language] {
				s.fn, w.anonymous = n, true
			}
			if recv := w.field(n, "receiver"); recv != nil {
				s.owner = w.receiverType(recv)
			}
			s.generics = w.genericsOf(n)
			scope = w.push(s)
			w.declareLambdaParameters(n, scope)
		}
	case flags&shMaybeDecl != 0:
		w.declare(n, scope, flags&shIsField != 0)
	case flags&shAssign != 0:
		w.reassigned(n, scope)
	}

	// A function that is the value of a named declaration takes that name.
	var valueChild *ts.Node
	childHint, childHintStart, childHasHint := "", uint32(0), false
	if value := w.hintedValue(n, flags); value != nil {
		if name := w.field(n, "name"); name != nil && name.NamedChildCount() == 0 {
			valueChild, childHint, childHintStart, childHasHint = value, w.text(name), name.StartByte(), true
		}
	}

	for _, c := range n.Children() {
		if c == nil || !c.IsNamed() {
			if c != nil && (w.language == "swift" || w.language == "solidity" || w.language == "c_sharp") {
				// Swift's `init`, `deinit` and `subscript`, Solidity's
				// `constructor` and a C# indexer's `this` are named by their
				// keyword, a token: without this they were members of no type.
				if _, wanted := w.want[c.StartByte()]; wanted {
					if _, seen := w.scopeAt[c.StartByte()]; !seen {
						w.scopeAt[c.StartByte()] = scope
					}
				}
			}
			continue
		}
		if c == valueChild {
			w.visit(c, scope, depth+1, childHint, childHintStart, childHasHint)
			continue
		}
		w.visit(c, scope, depth+1, "", 0, false)
	}
}

// hintedValue returns the value of a declaration that names it, where the
// node is a declaration at all. Asked only of declaration-shaped nodes, so the
// field lookup is not paid on every node of the tree.
func (w *shWalker) hintedValue(n *ts.Node, flags shFlags) *ts.Node {
	if flags&shMaybeDecl == 0 {
		return nil
	}
	return w.field(n, "value")
}

func (w *shWalker) push(s shScope) int {
	w.scopes = append(w.scopes, s)
	return len(w.scopes) - 1
}

func (w *shWalker) field(n *ts.Node, name string) *ts.Node {
	if c := n.ChildByFieldName(name, w.lang); c != nil || (w.language != "kotlin" && w.language != "objc") {
		return c
	}
	if w.language == "objc" {
		// An Objective-C method has no `body` field: the braces are a
		// compound_statement child. Without it a method was no scope, and a local
		// declared in it (`Store *store = ...`) was bound in the class's, where a
		// call in another method could not see it and this one could not use it.
		if name == "body" && n.Type(w.lang) == "method_definition" {
			for _, kid := range n.Children() {
				if c := kid; c != nil && c.Type(w.lang) == "compound_statement" {
					return c
				}
			}
		}
		return nil
	}
	return w.kotlinField(n, name)
}

func (w *shWalker) text(n *ts.Node) string { return n.Text(w.src) }

// classNameOf returns the name a class-like node declares, where it has both
// a name and a body. A `struct X` in a parameter list has a name and no body,
// and is a use of the type, not its declaration.
func (w *shWalker) classNameOf(n *ts.Node) (string, uint32, bool) {
	typ := n.Type(w.lang)
	if w.language == "objc" {
		// An @interface, an @implementation and an @protocol have no `name` or
		// `body` field: the first identifier is the type, and for a category
		// (`@implementation Cart (Printing)`) it is the class the category extends,
		// whose members they are.
		switch typ {
		case "class_interface", "class_implementation", "protocol_declaration":
			for _, kid := range n.Children() {
				if c := kid; c != nil && c.IsNamed() && c.Type(w.lang) == "identifier" {
					return w.text(c), c.StartByte(), true
				}
			}
		}
		return "", 0, false
	}
	if w.language == "dart" && isDartMixin(typ) {
		// `mixin Walker on Animal { ... }` has no `name` or `body` field: the
		// first identifier is the mixin and the class_body holds its members.
		var name *ts.Node
		body := false
		for _, kid := range n.Children() {
			switch {
			case kid == nil:
			case name == nil && kid.Type(w.lang) == "identifier":
				name = kid
			case kid.Type(w.lang) == "class_body":
				body = true
			}
		}
		if name == nil || !body {
			return "", 0, false
		}
		return w.text(name), name.StartByte(), true
	}
	nameNode := w.field(n, "name")
	switch typ {
	case "impl_item":
		// `impl Trait for Type`: the methods belong to Type.
		nameNode = w.field(n, "type")
	case "type_spec":
		// A Go type's fields are read from here; its methods carry their own
		// receiver.
		if w.field(n, "type") == nil {
			return "", 0, false
		}
	default:
		if w.field(n, "body") == nil {
			return "", 0, false
		}
	}
	if nameNode == nil {
		return "", 0, false
	}
	if w.language == "ruby" && nameNode.Type(w.lang) == "scope_resolution" {
		// `class Rake::NameSpace`: the class is NameSpace, and the name the
		// definition's tag points at is the last constant, not the path.
		if last := w.field(nameNode, "name"); last != nil {
			nameNode = last
		}
	}
	var name string
	if raw := w.text(nameNode); w.language == "kotlin" && strings.HasPrefix(raw, "`") {
		// A name in backticks is whatever it spells, and is not a type
		// expression for normalizeType to read; the symbol is named without
		// them (see registerNameFix in lang_kotlin.go).
		name = strings.Trim(raw, "`")
	} else {
		name = normalizeType(raw)
	}
	if i := strings.LastIndexAny(name, ".:"); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		return "", 0, false
	}
	return name, nameNode.StartByte(), true
}

// receiverType reads the type out of a Go method's receiver list.
func (w *shWalker) receiverType(recv *ts.Node) string {
	for _, c := range recv.Children() {
		if c == nil || !c.IsNamed() {
			continue
		}
		if t := w.field(c, "type"); t != nil {
			name := normalizeType(w.text(t))
			if j := strings.LastIndexAny(name, ".:"); j >= 0 {
				name = name[j+1:]
			}
			return name
		}
	}
	return ""
}

// shName is one declared identifier and where it was written.
type shName struct {
	text string
	at   uint32
}

// declare records what a declaration states about the names it binds.
func (w *shWalker) declare(n *ts.Node, scope int, isField bool) {
	if w.language == "objc" && n.Type(w.lang) == "method_parameter" {
		w.declareObjcParameter(n, scope)
		return
	}
	if w.language == "dart" {
		w.declareDart(n, scope)
		return
	}
	if writtenBindings[w.language][n.Type(w.lang)] {
		w.declareWritten(n, scope)
		return
	}
	if w.language == "zig" && w.declareZig(n, scope) {
		return
	}
	if w.field(n, "parameters") != nil || w.field(n, "body") != nil {
		// A function prototype or a nested definition, not a variable.
		return
	}
	if !w.plainAssignmentTarget(n) {
		return
	}
	var names []shName
	if w.language == "kotlin" {
		switch n.Type(w.lang) {
		case "class_parameter":
			if !kotlinHasValOrVar(n, w) {
				return // a plain constructor parameter is not a property
			}
			fallthrough
		case "parameter":
			for _, kid := range n.Children() {
				if c := kid; c != nil && c.Type(w.lang) == "simple_identifier" {
					names = append(names, shName{text: w.text(c), at: c.StartByte()})
					break
				}
			}
		}
	}
	if w.language == "kotlin" && n.Type(w.lang) == "property_declaration" {
		// The name and any stated type are in the variable_declaration child.
		for _, kid := range n.Children() {
			vd := kid
			if vd == nil || vd.Type(w.lang) != "variable_declaration" {
				continue
			}
			for _, kid := range vd.Children() {
				if c := kid; c != nil && c.Type(w.lang) == "simple_identifier" {
					names = append(names, shName{text: w.text(c), at: c.StartByte()})
				}
			}
		}
	}
	if w.language == "php" && n.Type(w.lang) == "property_element" {
		// Declared by its property_declaration, below, which holds the type.
		// Read again here with none, the property would be two declarations
		// that disagree, which is no type at all.
		return
	}
	if w.language == "php" && n.Type(w.lang) == "property_declaration" {
		// `private CachingStream $body;`: the names are the variables of the
		// property_element children, without the sigil a `$this->body` path
		// drops.
		for _, kid := range n.Children() {
			el := kid
			if el == nil || el.Type(w.lang) != "property_element" {
				continue
			}
			for _, kid := range el.Children() {
				if v := kid; v != nil && v.Type(w.lang) == "variable_name" {
					names = append(names, shName{text: strings.TrimPrefix(w.text(v), "$"), at: v.StartByte()})
					break
				}
			}
		}
	}
	// destructured is 1 for an object pattern, 2 for one that takes exactly
	// one member under its own name (`const { save } = ...`).
	destructured := 0
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		switch n.FieldNameForChild(i, w.lang) {
		case "name", "pattern", "declarator", "left":
			if returnedCallLanguages[w.language] && c.Type(w.lang) == "object_pattern" {
				destructured = 1
				if c.NamedChildCount() == 1 && c.NamedChild(0) != nil &&
					c.NamedChild(0).Type(w.lang) == "shorthand_property_identifier_pattern" {
					destructured = 2
				}
			}
			// The Swift grammar gives a parameter's TYPE the field `name` as well as
			// its name: `item: Item` declares `item` and, read by field alone, `Item`.
			// A local called `Item` made every `Item(...)` in the function an
			// indirect call of a value and bound it to nothing, which is the
			// initialiser of the type.
			if w.language == "swift" && strings.HasSuffix(c.Type(w.lang), "_type") {
				continue
			}
			names = w.declaredNames(c, names, 0)
		}
	}
	typeNode := w.field(n, "type")
	if typeNode == nil && w.language == "kotlin" {
		typeNode = w.kotlinStatedType(n)
	}
	if len(names) == 0 && typeNode != nil {
		// A grammar that puts the declarator beside the type with no field.
		for _, c := range n.Children() {
			if c != nil && c.IsNamed() && strings.Contains(c.Type(w.lang), "declarator") {
				names = w.declaredNames(c, names, 0)
			}
		}
	}
	if len(names) == 0 {
		return
	}

	if returnedCallLanguages[w.language] {
		if _, _, ok := requireTarget(n.ChildByFieldName("value", w.lang), w.lang, w.src); ok {
			// `const { send } = require("./a")` is an import, whatever it is
			// written as: send is the module's, and holds no call's result.
			return
		}
	}

	typ, args := "", ""
	if typeNode != nil {
		typ = normalizeType(w.text(typeNode))
		args = w.statedTypeArgs(w.text(typeNode), typ)
		if bound := w.rustBoundOf(n, typ); bound != "" {
			typ, args = bound, ""
		}
	}
	if w.language == "go" && typeNode == nil && len(names) > 1 {
		w.declareGoValues(n, names, scope, isField)
		return
	}
	value := w.valueOf(n)
	if typ == "" && value != nil {
		if w.flagsOf(value)&shMaybeFunc != 0 && value.NamedChildCount() > 0 && w.language != "cpp" {
			// `const run = () => {...}` declares a function, which the tags
			// query reports as a definition. It is not a local value. A C++
			// lambda is no definition (`auto f = [](int e) {...};`): the
			// variable holds it, and a call of f is a call of that value.
			return
		}
		typ = w.constructedType(value)
	}
	if typ == "" && w.language == "php" && len(names) == 1 {
		typ = w.phpDocblockVar(n, names[0].text)
	}
	target := w.bindingScope(scope, isField)
	var from uint32
	if typ == "" && value != nil && w.scopes[target].kind == shFunc {
		// Only a local: a field may be assigned again by any method.
		from = w.producerOf(value)
	}
	// once is true for a module-level `const x = f()` of a script: assigned
	// once, so every call on x in the module is made on what f returned
	// (`const userStore = useUserStore()` in a Vue <script setup>, then
	// `userStore.updateUser(u)` in a handler). A `let` may be assigned again
	// anywhere in the module and is left as it was.
	once := false
	if from == 0 && destructured == 0 && typ == "" && value != nil && !isField &&
		returnedCallLanguages[w.language] && w.scopes[target].kind == shFile && w.isConstDeclarator(n) {
		from = w.producerOf(value)
		once = from != 0
	}
	member := false
	if destructured > 0 {
		// A destructured name holds a member of the call's result, never the
		// result. `const { save } = useStore()` at the top of a module (a
		// Vue <script setup>, a component file) is read like a local: a
		// const is assigned once.
		from = 0
		if destructured == 2 && typ == "" && value != nil && !isField {
			from = w.producerOf(value)
			member = from != 0
		}
	}
	for _, name := range names {
		if _, done := w.declared[name.at]; done {
			continue
		}
		w.declared[name.at] = struct{}{}
		w.noteDeclaration(target, name)
		if len(names) == 1 {
			w.bindFrom(target, name.text, typ, from)
			if member || once {
				if b, ok := w.scopes[target].decls[name.text]; ok && b.from == from {
					b.member, b.once = member, once
					w.scopes[target].decls[name.text] = b
				}
			}
		} else {
			// `let (a, b) = pair()`: neither name holds what the call returns.
			w.bind(target, name.text, typ)
		}
		w.bindArgs(target, name.text, typ, args)
		if w.scopes[target].kind == shClass && (isField || w.scopes[scope].kind == shClass) {
			w.bindField(w.scopes[target].name, name.text, typ)
		}
		// TypeScript declares a field in a constructor's parameter list:
		// `constructor(private svc: Service)`.
		if typ != "" && w.hasAccessModifier(n) {
			if class := w.enclosingClass(scope); class >= 0 {
				w.bindField(w.scopes[class].name, name.text, typ)
			}
		}
	}
}

// assignmentNodes are the nodes that assign to a name already declared, in the
// languages whose return types are read (returns.go). PHP is left out: there
// an assignment is the declaration, and bind already withdraws a second one.
var assignmentNodes = map[string]bool{
	"assignment_expression": true, "augmented_assignment_expression": true,
	"compound_assignment_expr": true, "assignment": true,
}

// reassigned withdraws the call a local's type was read from when the function
// assigns the local again. `var o = repo.make(); o = repo.other(); o.save()`
// calls what `other` returns; the declaration's producer is then true for part
// of the function at most, and a producer is only worth linking when it holds
// for all of it. Any assignment counts, wherever it is in the function and
// whether or not it runs first: a loop assigns after the call it precedes.
// What the declaration states (a type, or a constructor) is kept, since the
// language keeps the variable to it.
func (w *shWalker) reassigned(n *ts.Node, scope int) {
	var target *ts.Node
	for _, f := range []string{"left", "target"} {
		if target = n.ChildByFieldName(f, w.lang); target != nil {
			break
		}
	}
	if target == nil {
		target = n.NamedChild(0)
	}
	// Swift wraps the name: directly_assignable_expression(simple_identifier).
	for i := 0; target != nil && target.NamedChildCount() == 1 && i < 3; i++ {
		target = target.NamedChild(0)
	}
	if target == nil || target.NamedChildCount() != 0 {
		return
	}
	name := w.text(target)
	if !isIdentifier(name) {
		return
	}
	if at, ok := w.selfCall(n, target, name); ok {
		// `x = x.f(a)`: whether the producer survives depends on what f
		// returns, which the resolver knows and this walk does not.
		if w.selfCalls == nil {
			w.selfCalls = make(map[uint32]struct{}, 4)
		}
		w.selfCalls[at] = struct{}{}
		return
	}
	for s := scope; s >= 0; s = w.scopes[s].parent {
		sc := &w.scopes[s]
		if sc.kind == shClass && !implicitThisLanguages[w.language] {
			continue
		}
		if b, ok := sc.decls[name]; ok {
			if b.from != 0 {
				b.from = 0
				sc.decls[name] = b
			}
			return
		}
	}
}

// selfCall reports whether the assignment is `name = name.f(args)` with
// nothing else on the right: a plain `=`, and a right side that is one call
// whose receiver is the variable itself (optionally unwrapped by `try`,
// `await`, `?.` or `!.`). It returns the start byte of f's name. A chain
// (`name.a.f()`, `name.f().g()`), another variable, a conditional, an
// operator-assignment or a call that is not the whole right side is not one.
func (w *shWalker) selfCall(n, target *ts.Node, name string) (uint32, bool) {
	switch n.Type(w.lang) {
	case "assignment_expression", "assignment":
	default:
		return 0, false
	}
	rhs := w.valueOf(n)
	if rhs == nil {
		rhs = w.field(n, "result")
	}
	if rhs == nil || rhs.StartByte() < target.EndByte() || int(rhs.StartByte()) > len(w.src) {
		return 0, false
	}
	if strings.TrimSpace(string(w.src[target.EndByte():rhs.StartByte()])) != "=" {
		return 0, false
	}
	at := w.producerOf(rhs)
	if at == 0 || at < rhs.StartByte() {
		return 0, false
	}
	pre := strings.TrimSpace(string(w.src[rhs.StartByte():at]))
	for _, kw := range []string{"try?", "try!", "try", "await"} {
		if rest, ok := strings.CutPrefix(pre, kw); ok && strings.HasPrefix(rest, " ") {
			pre = strings.TrimSpace(rest)
		}
	}
	for _, sep := range []string{".", "?.", "!."} {
		if pre == name+sep {
			return at, true
		}
	}
	return 0, false
}

func (w *shWalker) hasAccessModifier(n *ts.Node) bool {
	for _, kid := range n.Children() {
		if c := kid; c != nil && c.IsNamed() && c.Type(w.lang) == "accessibility_modifier" {
			return true
		}
	}
	return false
}

// plainAssignmentTarget reports whether a Ruby or PHP assignment writes a
// local variable by its plain name. An instance variable (`@order = ...`), a
// member (`$this->order = ...`, `obj.order = ...`), an index and a destructuring
// target are not locals the function declares, and reading them as such would
// type a name that another method also writes. Every other node, and every
// other language, passes.
func (w *shWalker) plainAssignmentTarget(n *ts.Node) bool {
	typ := n.Type(w.lang)
	if (w.language != "ruby" || typ != "assignment") && (w.language != "php" || typ != "assignment_expression") {
		return true
	}
	left := w.field(n, "left")
	if left == nil {
		return false
	}
	switch w.language {
	case "ruby":
		return left.Type(w.lang) == "identifier"
	default:
		return left.Type(w.lang) == "variable_name"
	}
}

// declaredNames appends the identifiers a declarator binds.
func (w *shWalker) declaredNames(n *ts.Node, out []shName, depth int) []shName {
	if n == nil || depth > 5 {
		return out
	}
	if n.NamedChildCount() == 0 {
		if s := w.text(n); isIdentifier(s) {
			return append(out, shName{text: strings.TrimLeft(s, "$@"), at: n.StartByte()})
		}
		return out
	}
	if w.field(n, "parameters") != nil {
		// A function declarator: the name declared is a function.
		return out
	}
	for _, f := range []string{"declarator", "name", "pattern"} {
		if c := w.field(n, f); c != nil {
			return w.declaredNames(c, out, depth+1)
		}
	}
	typ := n.Type(w.lang)
	if strings.Contains(typ, "list") || n.NamedChildCount() == 1 {
		// `a, b := f()`, or a wrapper around the one identifier.
		for i := 0; i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil && (c.NamedChildCount() == 0 || n.NamedChildCount() == 1) {
				out = w.declaredNames(c, out, depth+1)
			}
		}
	}
	return out
}

// valueOf returns the expression a declaration initialises its name with.
func (w *shWalker) valueOf(n *ts.Node) *ts.Node {
	if w.language == "kotlin" && n.Type(w.lang) == "property_declaration" {
		// Kotlin has no value field: the initialiser is the last named child that
		// is not the declared name or its type.
		kids := n.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			if c := kids[i]; c != nil && c.IsNamed() {
				if t := c.Type(w.lang); t != "variable_declaration" && t != "binding_pattern_kind" {
					return c
				}
			}
		}
		return nil
	}
	if v := w.field(n, "value"); v != nil {
		return v
	}
	if v := w.field(n, "right"); v != nil {
		return v
	}
	// Java and C++ hang the value off the declarator, in a field of its own.
	// C# hangs it there with no field at all, as the declarator's last child.
	d := w.field(n, "declarator")
	for i := 0; d == nil && i < n.ChildCount(); i++ {
		if c := n.Child(i); c != nil && c.IsNamed() && strings.Contains(c.Type(w.lang), "declarator") {
			d = c
		}
	}
	if d == nil {
		return nil
	}
	if v := w.field(d, "value"); v != nil {
		return v
	}
	if count := d.NamedChildCount(); count >= 2 {
		if last := d.NamedChild(count - 1); last != nil && last.NamedChildCount() > 0 {
			return last
		}
	}
	return nil
}

// constructedType reads the type out of a value that constructs one outright:
// `&Client{}`, `new Queue()`, `Config { .. }`.
func (w *shWalker) constructedType(value *ts.Node) string {
	text := strings.TrimSpace(w.text(value))
	if len(text) > shapeMaxReceiver {
		text = text[:shapeMaxReceiver]
	}
	// Go's expression_list wraps a single value.
	text = strings.TrimPrefix(text, "&")
	text = strings.TrimSpace(text)
	if w.language == "go" {
		if typ := goAssertedType(text); typ != "" {
			return typ
		}
	}
	switch {
	case w.language == "ruby":
		// `Queue.new`, `Rack::Mutex.new(arg)`: the same reading a receiver gets.
		return constructedReceiver("ruby", text)
	case w.language == "rust" && rustConstructorCall(text) != "":
		// `let x = Cart::new(...)` is a Cart by the language's own convention.
		return rustConstructorCall(text)
	case w.language == "php" && strings.HasPrefix(text, "new "):
		// `new Http\Request()`: the class with the namespace it is written with.
		name := phpLeadingClassName(strings.TrimSpace(text[len("new "):]))
		if strings.Contains(name, `\`) {
			return name
		}
		return normalizeType(name)
	case strings.HasPrefix(text, "new "):
		return normalizeType(leadingTypeName(strings.TrimSpace(text[len("new "):])))
	case strings.HasPrefix(text, "new("):
		rest := text[len("new("):]
		if i := strings.IndexByte(rest, ')'); i > 0 {
			return normalizeType(rest[:i])
		}
		return ""
	}
	name := leadingTypeName(text)
	if name == "" || len(name) >= len(text) {
		return ""
	}
	rest := strings.TrimLeft(text[len(name):], " \t")
	switch {
	case strings.HasPrefix(rest, "{") && w.language != "javascript" && w.language != "typescript" && w.language != "tsx":
		// A composite or struct literal: `Client{...}`, `Config { .. }`.
		return normalizeType(name)
	case strings.HasPrefix(rest, "(") && callConstructsLanguages[w.language] && name[0] >= 'A' && name[0] <= 'Z':
		// In Swift and Dart `Money.zero()` is a static function or a named
		// constructor, and the value is not a `Money.zero`; only a call that ends
		// in a capitalised name (`Money(...)`, `Outer.Inner(...)`) states the type.
		// Otherwise it would type `sum` in `var sum = Money.zero()` as a type that does not
		// exist, so `sum.adding(x)` would name a type nothing declares and be dropped.
		// Kotlin's `FunSpec.builder("x")` is a companion's function in the same way,
		// and `val b = FunSpec.builder("x")` is what it returns, not a `FunSpec.builder`.
		if (w.language == "swift" || w.language == "dart" || w.language == "kotlin") && !isCapitalised(name[strings.LastIndexByte(name, '.')+1:]) {
			return ""
		}
		return normalizeType(name)
	}
	return ""
}

// declareGoValues binds the names of a Go declaration of several names with
// no stated type: `a, b := x, y` and `res, err := f()`. With one value per
// name, each name holds its own value, read as a single declaration's is
// (`a, b := X{}, Y{}` makes b a Y, not an X). With one value for several
// names, the value is a call, a type assertion, a map index or a channel
// receive, and only the first name holds what the expression states: a call's
// first result (returns.go reads a function's first result as its return
// type) or an assertion's type (`r, ok := v.(*T)`). The other names hold an
// error, a bool or a later result, which nothing here reads.
//
// A Go variable keeps the type it was declared with, so an assignment later in
// the function (`res, err = g()`) cannot make it another type, and no later
// assignment withdraws what is bound here.
func (w *shWalker) declareGoValues(n *ts.Node, names []shName, scope int, isField bool) {
	var values []*ts.Node
	if value := w.valueOf(n); value != nil {
		if value.Type(w.lang) == "expression_list" {
			for i := 0; i < value.NamedChildCount(); i++ {
				if c := value.NamedChild(i); c != nil {
					values = append(values, c)
				}
			}
		} else {
			values = append(values, value)
		}
	}
	target := w.bindingScope(scope, isField)
	for i, name := range names {
		if _, done := w.declared[name.at]; done {
			continue
		}
		w.declared[name.at] = struct{}{}
		w.noteDeclaration(target, name)
		typ, from := "", uint32(0)
		switch {
		case len(values) == len(names):
			v := values[i]
			if w.flagsOf(v)&shMaybeFunc != 0 && v.NamedChildCount() > 0 {
				// A function literal is a value of a func type, no named type.
				break
			}
			typ = w.constructedType(v)
			if typ == "" && w.scopes[target].kind == shFunc {
				from = w.producerOf(v)
			}
		case len(values) == 1 && i == 0:
			typ = goAssertedType(strings.TrimSpace(w.text(values[0])))
			if typ == "" && w.scopes[target].kind == shFunc {
				from = w.producerOf(values[0])
			}
		}
		w.bindFrom(target, name.text, typ, from)
	}
}

// goAssertedType returns T for a Go type assertion `v.(T)` or `v.(*T)`, and ""
// for anything else. The language panics (or, in the comma-ok form, yields a
// zero T) when the value is not a T, so a call on the result is a call on T.
// A qualified type (`v.(*http.Request)`) names a type of another package that
// one of the repository's may share a name with, and is refused, as a
// qualified result type is (plainGoReturnType); so is a generic instantiation,
// a predeclared type and `v.(type)`.
func goAssertedType(text string) string {
	if !strings.HasSuffix(text, ")") {
		return ""
	}
	depth := 0
	open := -1
	for i := len(text) - 1; i >= 0 && open < 0; i-- {
		switch text[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				open = i
			}
		}
	}
	if open < 2 || text[open-1] != '.' {
		return ""
	}
	inner := strings.TrimSpace(text[open+1 : len(text)-1])
	inner = strings.TrimSpace(strings.TrimPrefix(inner, "*"))
	if !isIdentifier(inner) || inner == "type" || goPredeclared[inner] {
		return ""
	}
	return inner
}

// rustConstructorCall returns the type of a value that is exactly one call of
// the conventional constructor, `Cart::new(...)` or `Cart::default()`, and "" for anything else:
// another associated function (whose return type nothing in this file states),
// a call followed by any tail but the ones below, and a call whose qualifier is
// a module (`cart::new()`, lower case) rather than a type.
//
// The tails that keep the type are the ones that unwrap a fallible `new`:
// `?`, `.unwrap()`, `.expect(..)`, `.context(..)` and `.with_context(..)`.
// `let t = Tracker::new().context("open")?;` holds a Tracker whichever of
// Tracker, Result<Tracker> or Option<Tracker> `new` returns.
func rustConstructorCall(text string) string {
	name := leadingTypeName(text)
	typ, ok := strings.CutSuffix(name, "::new")
	if !ok {
		// `Default::default` is Self by the trait that names it.
		if typ, ok = strings.CutSuffix(name, "::default"); !ok {
			return ""
		}
	}
	last := typ
	if i := strings.LastIndex(typ, "::"); i >= 0 {
		last = typ[i+len("::"):]
	}
	if !isCapitalised(last) || last == "Default" || last == "Self" {
		// `Default::default()` names the trait and `Self::new()` the enclosing
		// type, neither of which is a type to bind the variable to.
		return ""
	}
	rest := strings.TrimSpace(text[len(name):])
	end := rustGroupEnd(rest)
	if end < 0 {
		return ""
	}
	rest = strings.TrimSpace(rest[end:])
	for rest != "" {
		if rest[0] == '?' {
			rest = strings.TrimSpace(rest[1:])
			continue
		}
		matched := false
		for _, m := range []string{".unwrap", ".expect", ".context", ".with_context"} {
			tail, ok := strings.CutPrefix(rest, m)
			if !ok {
				continue
			}
			tail = strings.TrimSpace(tail)
			end := rustGroupEnd(tail)
			if end < 0 {
				return ""
			}
			rest, matched = strings.TrimSpace(tail[end:]), true
			break
		}
		if !matched {
			return ""
		}
	}
	return normalizeType(typ)
}

// rustGroupEnd returns the index just past the parenthesis group that text
// opens with, reading a string literal as one token, or -1 when text does not
// begin with a balanced group.
func rustGroupEnd(text string) int {
	if text == "" || text[0] != '(' {
		return -1
	}
	depth := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '"':
			for i++; i < len(text) && text[i] != '"'; i++ {
				if text[i] == '\\' {
					i++
				}
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// leadingTypeName returns the dotted or scoped identifier text begins with.
func leadingTypeName(text string) string {
	i := 0
	for i < len(text) {
		c := text[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == ':' {
			i++
			continue
		}
		break
	}
	return strings.TrimRight(text[:i], ".:")
}

// bindingScope picks the scope a declaration binds in: a field in its class,
// anything else in the innermost function, or failing one in whatever
// encloses it.
func (w *shWalker) bindingScope(scope int, isField bool) int {
	if isField {
		if class := w.enclosingClass(scope); class >= 0 && w.scopes[scope].kind == shClass {
			return class
		}
	}
	return scope
}

func (w *shWalker) enclosingClass(scope int) int {
	for s := scope; s >= 0; s = w.scopes[s].parent {
		if w.scopes[s].kind == shClass {
			return s
		}
	}
	return -1
}

// bind records one declaration of a name. A second declaration that states a
// different type, or none, withdraws the first.
func (w *shWalker) bind(scope int, name, typ string) { w.bindFrom(scope, name, typ, 0) }

// bindFrom is bind for a declaration that may assign the result of a call. A
// second declaration of the name withdraws the call as it withdraws a type,
// unless both name the same call (one declaration met twice).
func (w *shWalker) bindFrom(scope int, name, typ string, from uint32) {
	s := &w.scopes[scope]
	if s.decls == nil {
		s.decls = make(map[string]shBinding, 8)
	}
	if prev, seen := s.decls[name]; seen && prev.typ == typ && prev.from != from && prev.from != 0 && from != 0 &&
		w.producerKeys[from] != "" && w.producerKeys[from] == w.producerKeys[prev.from] {
		// The same callee, called again: the variable is shadowed by a value the
		// same function makes. The first producer stands for both.
		return
	}
	if prev, seen := s.decls[name]; seen && (prev.typ != typ || prev.from != from) {
		s.decls[name] = shBinding{typ: prev.typ}
		if prev.typ != typ {
			s.decls[name] = shBinding{}
		}
		return
	}
	prev := s.decls[name]
	s.decls[name] = shBinding{typ: typ, from: from, args: prev.args, argsSeen: prev.argsSeen}
}

// statedTypeArgs is the canonical generic argument list of a stated type, for
// a language whose arguments are kept, when normalizeType kept the type the
// arguments belong to (it unwraps `Optional<Foo>` to Foo, whose arguments
// those are not).
func (w *shWalker) statedTypeArgs(text, typ string) string {
	if typ == "" || !typeArgLanguages[w.language] {
		return ""
	}
	t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), ":"))
	i := strings.IndexByte(t, '<')
	if i <= 0 || normalizeType(t[:i]) != typ {
		return ""
	}
	return typeArgumentsOf(t)
}

// bindArgs records the generic arguments of the type a declaration of name
// states, when that declaration's type is the one bound. A second declaration
// with other arguments withdraws them.
func (w *shWalker) bindArgs(scope int, name, typ, args string) {
	b, ok := w.scopes[scope].decls[name]
	if !ok || typ == "" || b.typ != typ {
		return
	}
	if b.argsSeen && b.args != args {
		b.args = ""
	} else if !b.argsSeen {
		b.args, b.argsSeen = args, true
	}
	w.scopes[scope].decls[name] = b
}

func (w *shWalker) bindField(class, name, typ string) {
	if class == "" {
		return
	}
	m := w.fields[class]
	if m == nil {
		m = make(map[string]shBinding, 8)
		w.fields[class] = m
	}
	if prev, seen := m[name]; seen && prev.typ != typ {
		m[name] = shBinding{}
		return
	}
	m[name] = shBinding{typ: typ}
}

// lookup returns the type the nearest declaration of a name states. found is
// true when a declaration was met at all, typed or not: a name declared
// without a type is a value of unknown type, not an undeclared name. local is
// true when that declaration is in a function — a parameter or a variable.
func (w *shWalker) lookup(scope int, name string) (typ string, found, local bool) {
	b, found, local := w.lookupBinding(scope, name)
	return b.typ, found, local
}

// lookupBinding is lookup returning the whole binding.
func (w *shWalker) lookupBinding(scope int, name string) (b shBinding, found, local bool) {
	for s := scope; s >= 0; s = w.scopes[s].parent {
		sc := &w.scopes[s]
		if sc.kind == shClass && !implicitThisLanguages[w.language] {
			continue
		}
		if b, ok := sc.decls[name]; ok {
			return b, true, sc.kind == shFunc
		}
	}
	return shBinding{}, false, false
}

// typedShape replaces a variable with the type the source states for it.
func (w *shWalker) typedShape(shape callShape, scope int, name string) callShape {
	switch shape.kind {
	case model.ReceiverBare:
		// `callback()` where callback is a parameter names no definition —
		// in a language where a variable can be called at all.
		if b, found, _ := w.lookupBinding(scope, name); found && b.member && b.from != 0 {
			// `const { save } = useStore(); save()`: the member save of what
			// useStore returns (infer/destructured.go).
			shape.indirect, shape.member, shape.from = true, true, b.from
			break
		}
		if b, found, local := w.lookupBinding(scope, name); found && local && !callsNeverReachVariables[w.language] {
			shape.indirect = true
			if returnedCallLanguages[w.language] {
				// `const use = make(); use()`: the local holds what make
				// returned, which the resolver may know (returned.go in
				// internal/resolve/infer).
				shape.from = b.from
			}
		}
	case model.ReceiverName:
		b, found, local := w.lookupBinding(scope, strings.TrimLeft(shape.receiver, "$@"))
		switch {
		case b.typ != "" && w.language == "kotlin" && w.genericBound(scope, b.typ) != "":
			// `root: T` where the function declares `<T : Cmd>`: a Cmd.
			return callShape{kind: model.ReceiverType, receiver: w.genericBound(scope, b.typ)}
		case w.templateParam(scope, b.typ):
			// `Impl impl_` in `template <class Impl>`: of no class that is known,
			// and not of one named Impl.
			return callShape{kind: model.ReceiverExpr, receiver: model.OpaqueReceiver}
		case b.typ != "":
			return callShape{kind: model.ReceiverType, receiver: b.typ, typeArgs: b.args}
		case found:
			// Declared, with no type the source states: a value, which rules
			// out reading the name as an import, a module or a type. A local
			// assigned one call's result carries that call, whose return type
			// the resolver may know (returned.go). A field does not: another
			// method may assign it.
			sh := callShape{kind: model.ReceiverValue, receiver: shape.receiver}
			if (local || b.once) && !b.member {
				sh.from = b.from
			}
			return sh
		}
	case model.ReceiverScope:
		// `V::splat(x)` where V is a type parameter bounded by a trait: a call
		// of the trait's function, as `Vector::splat(x)` is.
		if bound := w.genericBound(scope, shape.receiver); bound != "" {
			return callShape{kind: model.ReceiverType, receiver: bound}
		}
	case model.ReceiverPath:
		segments := strings.Split(shape.receiver, ".")
		if strings.Contains(shape.receiver, "::") || len(segments) < 2 {
			return shape
		}
		// `this.reader.peek()`, `t.in.Get()`: the head's type, then each
		// field's declared type in turn.
		typ := ""
		if selfTokens[segments[0]] {
			if class := w.enclosingClass(scope); class >= 0 {
				typ = w.scopes[class].name
			} else if owner := w.enclosingOwner(scope); owner != "" {
				typ = owner
			}
		} else {
			typ, _, _ = w.lookup(scope, strings.TrimLeft(segments[0], "$@"))
		}
		for _, field := range segments[1:] {
			if typ == "" {
				return shape
			}
			typ = w.fields[lastTypeSegment(typ)][strings.TrimLeft(field, "$@")].typ
		}
		if bound := w.genericBound(scope, typ); bound != "" {
			// `self.aut.f()` where the field's type is a parameter the impl bounds.
			typ = bound
		}
		if typ != "" {
			return callShape{kind: model.ReceiverType, receiver: typ}
		}
	}
	return shape
}

func (w *shWalker) enclosingOwner(scope int) string {
	for s := scope; s >= 0; s = w.scopes[s].parent {
		if w.scopes[s].owner != "" {
			return w.scopes[s].owner
		}
	}
	return ""
}

func lastTypeSegment(typ string) string {
	if i := strings.LastIndexAny(typ, ".:"); i >= 0 {
		return typ[i+1:]
	}
	return typ
}

// qualifiedName returns a definition's name qualified by what encloses it,
// following pyscope.go: a member is `Class.member`, and anything defined in a
// function carries the `<locals>` marker — `build.<locals>.Item`.
func (w *shWalker) qualifiedName(tag ts.Tag, scope int) string {
	name := tag.Name
	at := tag.NameRange.StartByte

	// The scope a definition IS — a class's own name sits inside the class
	// node — is not a scope it is IN.
	if s := &w.scopes[scope]; s.hasName && s.nameStart == at && scope > 0 {
		if s.owner != "" {
			return s.owner + "." + name
		}
		scope = s.parent
	}

	// C++ defines a member outside its class: `void Iter::Seek(...)`.
	if owner := w.writtenOwner(at); owner != "" {
		return owner + "." + name
	}

	var parts []string
	for s := scope; s > 0; s = w.scopes[s].parent {
		sc := &w.scopes[s]
		switch {
		case sc.kind == shClass:
			parts = append(parts, sc.name)
		case sc.name != "":
			parts = append(parts, pyLocals, sc.name)
			if sc.owner != "" {
				parts = append(parts, sc.owner)
			}
		}
	}
	if len(parts) == 0 {
		return name
	}
	var b strings.Builder
	for i := len(parts) - 1; i >= 0; i-- {
		b.WriteString(parts[i])
		b.WriteByte('.')
	}
	b.WriteString(name)
	return b.String()
}

// writtenOwner returns the identifier a definition's name is qualified by in
// the source itself, `Iter` in `Iter::Seek`, or "".
func (w *shWalker) writtenOwner(at uint32) string {
	if w.language != "cpp" && w.language != "c" {
		return ""
	}
	i := int(at)
	if i < 3 || w.src[i-1] != ':' || w.src[i-2] != ':' {
		return ""
	}
	end := i - 2
	// Skip template arguments: `Foo<T>::bar`.
	if end > 0 && w.src[end-1] == '>' {
		depth := 0
		for end > 0 {
			end--
			if w.src[end] == '>' {
				depth++
			} else if w.src[end] == '<' {
				depth--
				if depth == 0 {
					break
				}
			}
		}
	}
	start := end
	for start > 0 {
		c := w.src[start-1]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
			start--
			continue
		}
		break
	}
	owner := string(w.src[start:end])
	if !isIdentifier(owner) {
		return ""
	}
	return owner
}

// transparentWrappers are generic types whose methods are, for a call written
// on a value of them, the methods of what they wrap: a `Box<Foo>` or an
// `Arc<Foo>` dereferences to Foo, and a `unique_ptr<Foo>` is used through `->`.
var transparentWrappers = map[string]bool{
	"Box": true, "Rc": true, "Arc": true,
	"unique_ptr": true, "shared_ptr": true, "std::unique_ptr": true, "std::shared_ptr": true,
}

// unnameableTypes are words a declaration writes where a type goes that name
// no type: inference keywords and the top types.
var unnameableTypes = map[string]bool{
	"var": true, "val": true, "let": true, "auto": true, "def": true, "dynamic": true,
	"any": true, "unknown": true, "object": true, "void": true, "interface": true,
	"func": true, "fn": true, "mut": true, "const": true,
}

// normalizeType reduces the text of a type to the name of the type a method
// call on a value of it would reach: `*Context` and `&mut Context` are
// Context, `List<String>` is List, `h.ResponseWriter` stays qualified. It
// returns "" for anything that names no single type — a slice, a map, a
// function type, a union, an inference keyword.
func normalizeType(text string) string {
	t := strings.TrimSpace(text)
	if i := strings.IndexAny(t, "\r\n"); i >= 0 {
		return ""
	}
	// TypeScript's annotation node includes the colon.
	t = strings.TrimSpace(strings.TrimPrefix(t, ":"))
	for changed := true; changed; {
		changed = false
		for _, prefix := range []string{"*", "&", "mut ", "const ", "final ", "readonly ", "dyn ", "impl ",
			"struct ", "class ", "enum ", "volatile ", "static ", "ref ", "out ", "in ", "?"} {
			if strings.HasPrefix(t, prefix) {
				t = strings.TrimSpace(t[len(prefix):])
				changed = true
			}
		}
		// A Rust lifetime: `&'a Foo`.
		if strings.HasPrefix(t, "'") {
			if i := strings.IndexByte(t, ' '); i > 0 {
				t = strings.TrimSpace(t[i+1:])
				changed = true
			}
		}
	}
	for strings.HasSuffix(t, "*") || strings.HasSuffix(t, "&") || strings.HasSuffix(t, "?") || strings.HasSuffix(t, "!") {
		t = strings.TrimSpace(t[:len(t)-1])
	}
	t = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t), " const"))
	if t == "" || t[0] == '[' || t[0] == '(' || t[0] == '{' || strings.HasSuffix(t, "[]") {
		return ""
	}
	if i := strings.IndexByte(t, '<'); i > 0 && strings.HasSuffix(t, ">") {
		outer, inner := t[:i], t[i+1:len(t)-1]
		if (transparentWrappers[outer] || transparentWrappers[pathWrapperName(outer)]) && !strings.ContainsAny(inner, ",") {
			return normalizeType(inner)
		}
		t = outer
	} else if i := strings.IndexByte(t, '['); i > 0 && strings.HasSuffix(t, "]") && !strings.HasPrefix(t, "map[") {
		// Go and Scala write type arguments in brackets.
		t = t[:i]
	}
	if strings.HasPrefix(t, "map[") || strings.HasPrefix(t, "chan ") || strings.HasPrefix(t, "func(") || strings.HasPrefix(t, "fn(") {
		return ""
	}
	segments, _, ok := splitReceiver(t)
	if !ok || unnameableTypes[t] {
		return ""
	}
	for _, seg := range segments {
		if strings.ContainsAny(seg, "@?!") {
			return ""
		}
	}
	return t
}

func isCapitalised(s string) bool { return s != "" && s[0] >= 'A' && s[0] <= 'Z' }

// objcReceiver classifies the receiver of a message send, written between the
// opening bracket and the first selector part.
func objcReceiver(text string) callShape {
	if inner, ok := strings.CutPrefix(text, "["); ok && strings.HasSuffix(inner, "]") {
		// [Item alloc] and [Item new] state that the value is an Item.
		body := strings.TrimSuffix(inner, "]")
		if rest, ok := strings.CutPrefix(body, "[self class]"); ok {
			body = "self.class" + rest
		}
		fields := strings.Fields(body)
		if len(fields) == 2 && (fields[1] == "alloc" || fields[1] == "new") && isCapitalised(fields[0]) && isIdentifier(fields[0]) {
			return callShape{kind: model.ReceiverType, receiver: fields[0]}
		}
		// [self class] is the class the method is written in, as self.class is.
		if len(fields) == 2 && fields[0] == "self" && fields[1] == "class" {
			return callShape{kind: model.ReceiverPath, receiver: ObjCOwnClass}
		}
		// [self alloc], [self new], [self.class alloc] and [[self class] alloc]
		// make an instance of that class.
		if len(fields) == 2 && (fields[1] == "alloc" || fields[1] == "new") &&
			(fields[0] == "self" || fields[0] == "self.class") {
			return callShape{kind: model.ReceiverType, receiver: ObjCOwnInstance}
		}
		return callShape{kind: model.ReceiverExpr, receiver: model.OpaqueReceiver}
	}
	return classifyReceiver("objc", text, ".")
}

// ObjCOwnClass and ObjCOwnInstance are the receivers recorded for a message to
// the class an Objective-C method is written in (`[self.class make]`, `[[self
// class] make]`) and to a new instance of it (`[[self alloc] initWith:x]`).
// Neither names the class: the resolver reads it from where the call is.
const (
	ObjCOwnClass    = "self.class"
	ObjCOwnInstance = "self"
)

// declareObjcParameter records a method parameter, `:(Item *)item`. The grammar
// gives it no fields: the type is the type_identifier inside its method_type
// and the name is the identifier after it. `id`, a primitive and a block type
// state no class and leave the name an untyped local.
func (w *shWalker) declareObjcParameter(n *ts.Node, scope int) {
	var name *ts.Node
	typ := ""
	for _, kid := range n.Children() {
		c := kid
		if c == nil || !c.IsNamed() {
			continue
		}
		switch c.Type(w.lang) {
		case "identifier":
			name = c
		case "method_type":
			for _, kid := range c.Children() {
				tn := kid
				if tn == nil || tn.Type(w.lang) != "type_name" {
					continue
				}
				for _, kid := range tn.Children() {
					if id := kid; id != nil && id.Type(w.lang) == "type_identifier" {
						typ = w.text(id)
					}
				}
			}
		}
	}
	if name == nil {
		return
	}
	if _, done := w.declared[name.StartByte()]; done {
		return
	}
	w.declared[name.StartByte()] = struct{}{}
	w.bind(scope, w.text(name), typ)
}

// declareDart records what a Dart declaration states: a field or a top-level
// variable (`final Store store;`), a parameter (`Item item`) and a local
// (`Item y = ...`). The grammar gives none of them a `type` field: the type is
// the type_identifier written before the name, and `var` and `final` with no
// type state none.
func (w *shWalker) declareDart(n *ts.Node, scope int) {
	if n.Type(w.lang) == "formal_parameter" && !dartIsLocal(n, w.lang) {
		// A parameter of a method or a top-level function: declared in the scope
		// of the body it belongs to (declareDartParameters), not in the class,
		// where it read as a field.
		return
	}
	w.declareDartNames(n, scope)
}

// declareZig binds a Zig `var`/`const` or parameter to the type it states:
// `var eds: std.ArrayList(T) = ...` and `list: *std.ArrayList(u8)` are values of
// std.ArrayList, so `eds.append(x)` is a call into the standard library and
// not of a repository method that happens to be named append. Without a stated
// type, a value made by a call on a `std.` path (`std.ArrayList(u8).init(a)`)
// is a standard-library value too. A declaration that states neither is left
// to the general reading (false), which links it to the call that made it. The
// name is the first identifier, the type follows `:` and the value `=`.
//
// Measured on zigtools/zls: `eds.appendAssumeCapacity(...)` (src/diff.zig:49)
// was bound to Completions.appendAssumeCapacity, and `stack.pop()`
// (src/features/selection_range.zig:54) to the repository's Stack.pop at
// medium, both on a std.ArrayList declared a few lines up.
func (w *shWalker) declareZig(n *ts.Node, scope int) bool {
	switch n.Type(w.lang) {
	case "variable_declaration", "parameter":
	default:
		return false
	}
	var name, typeNode, value *ts.Node
	after := ""
	for _, c := range n.Children() {
		if c == nil {
			continue
		}
		if !c.IsNamed() {
			switch t := strings.TrimSpace(w.text(c)); t {
			case ":", "=":
				after = t
			}
			continue
		}
		switch {
		case name == nil && c.Type(w.lang) == "identifier" && after == "":
			name = c
		case after == ":" && typeNode == nil:
			typeNode = c
		case after == "=" && value == nil:
			value = c
		}
	}
	if name == nil || (value != nil && strings.HasPrefix(strings.TrimSpace(w.text(value)), "@import")) {
		return false
	}
	if _, done := w.declared[name.StartByte()]; done {
		return true
	}
	typ := ""
	if typeNode != nil {
		typ = zigTypeName(w.text(typeNode))
	} else if value != nil {
		typ = w.zigMadeByStd(value)
	}
	target := w.bindingScope(scope, false)
	text := w.text(name)
	if w.zigUnsure == nil {
		w.zigUnsure = map[int]map[string]bool{}
	}
	if w.zigUnsure[target] == nil {
		w.zigUnsure[target] = map[string]bool{}
	}
	decls := w.scopes[target].decls
	prev, typed := decls[text]
	typed = typed && prev.typ != ""
	if typ == "" || w.zigUnsure[target][text] || (typed && prev.typ != typ) {
		// No type stated and none made by std, or a name the function
		// declares more than one way: the general reading, which links a
		// local to the call it was initialised from, and no stated type.
		w.zigUnsure[target][text] = true
		if typed {
			delete(decls, text)
		}
		return false
	}
	w.declared[name.StartByte()] = struct{}{}
	w.bind(target, text, typ)
	if value == nil {
		return true
	}
	// `= try .initCapacity(a, n)` and `= .empty`: a decl literal, resolved in
	// the declared type.
	v := value
	if v.Type(w.lang) == "try_expression" && v.NamedChildCount() == 1 {
		v = v.NamedChild(0)
	}
	if v.Type(w.lang) != "call_expression" || v.NamedChildCount() == 0 {
		return true
	}
	fn := v.NamedChild(0)
	if fn.Type(w.lang) != "field_expression" || fn.NamedChildCount() != 1 || !strings.HasPrefix(strings.TrimSpace(w.text(fn)), ".") {
		return true
	}
	if w.zigLiterals == nil {
		w.zigLiterals = map[uint32]string{}
	}
	w.zigLiterals[fn.NamedChild(0).StartByte()] = typ
	return true
}

// zigTypeName is the type a Zig type expression names, without the pointer,
// optional and const in front and the arguments of a type function after:
// `*const std.ArrayList(u8)` is std.ArrayList. "" for anything else (a slice,
// an array, an error union, an anonymous container).
func zigTypeName(text string) string {
	t := strings.TrimSpace(text)
	for changed := true; changed; {
		changed = false
		for _, p := range []string{"*", "?", "const ", "volatile "} {
			if strings.HasPrefix(t, p) {
				t, changed = strings.TrimSpace(t[len(p):]), true
			}
		}
	}
	if i := strings.IndexByte(t, '('); i > 0 && strings.HasSuffix(t, ")") {
		t = t[:i]
	}
	for _, r := range t {
		if r != '.' && r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return ""
		}
	}
	if t == "" || t[0] == '.' || strings.HasSuffix(t, ".") {
		return ""
	}
	return t
}

// zigMadeByStd is the standard-library type a value is made by, for a value
// that is a call on a `std.` path (`std.ArrayList(u8).init(a)`,
// `std.StringHashMap(V).init(a)`, `try std.fs.cwd().openFile(p, .{})`): the
// path up to its first call. "" for anything else. Whatever such a call
// returns is a value of the standard library, never of the repository.
func zigMadeByStd(text string) string {
	t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "try "))
	if !strings.HasPrefix(t, "std.") {
		return ""
	}
	if i := strings.IndexByte(t, '('); i > 0 {
		t = t[:i]
	}
	return zigTypeName(t)
}

func (w *shWalker) zigMadeByStd(value *ts.Node) string { return zigMadeByStd(w.text(value)) }

// declareDartParameters declares the parameters of the signature written
// before a Dart function body in the body's scope. The grammar makes the
// signature and the body siblings, so the walk meets the parameters outside the
// function; a call of one (`orElse()`, `callback(x)`) is a call of a value.
// The parameters of a function-typed parameter (`R Function(int v) f`,
// `void cb(int a)`) are not the function's own and are left out.
func (w *shWalker) declareDartParameters(body *ts.Node, scope int) {
	sig := body.PrevSibling()
	for sig != nil && !sig.IsNamed() {
		sig = sig.PrevSibling()
	}
	if sig == nil {
		return
	}
	var walk func(n *ts.Node)
	walk = func(n *ts.Node) {
		for i := 0; i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c == nil {
				continue
			}
			switch c.Type(w.lang) {
			case "formal_parameter":
				w.declareDartNames(c, scope)
			case "formal_parameter_list", "optional_formal_parameters", "function_signature",
				"method_signature", "constructor_signature", "factory_constructor_signature",
				"constant_constructor_signature", "operator_signature", "getter_signature", "setter_signature":
				walk(c)
			}
		}
	}
	// A lambda, `(x) { ... }`, writes its parameter list right before its body:
	// a formal_parameter_list is walked as any signature is.
	walk(sig)
}

func (w *shWalker) declareDartNames(n *ts.Node, scope int) {
	var names []*ts.Node
	typ, constructed := "", ""
	var from uint32 // the call a local was initialised from, when it is a bare call
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		switch c.Type(w.lang) {
		case "type_identifier":
			typ = w.text(c)
		case "identifier":
			switch field := n.FieldNameForChild(i, w.lang); {
			case field == "name", field == "" && n.Type(w.lang) == "formal_parameter":
				// A function-typed parameter, `R orElse()`, gives its name no field.
				names = append(names, c)
			case field == "value":
				// `var cart = Cart(store)`: a capitalised name called at once, with
				// nothing chained after the argument list, constructs that type. The
				// grammar spreads the call over siblings (the name, then a selector
				// holding the arguments), so it is read from them. A cascade after it
				// (`Cart(store)..open()`) leaves the value what it was.
				if sel := c.NextSibling(); sel != nil && sel.Type(w.lang) == "selector" && dartEndsValue(sel, w.lang) &&
					isCapitalised(w.text(c)) && sel.NamedChildCount() > 0 && sel.NamedChild(0).Type(w.lang) == "argument_part" {
					constructed = w.text(c)
				} else if sel != nil && sel.Type(w.lang) == "selector" && sel.NextSibling() == nil &&
					!isCapitalised(w.text(c)) && sel.NamedChildCount() > 0 && sel.NamedChild(0).Type(w.lang) == "argument_part" {
					// `var y = make()`: a bare call, whose declared return type
					// types `y` (returned.go).
					from = c.StartByte()
				}
			}
		case "initialized_identifier_list":
			for _, kid := range c.Children() {
				if ii := kid; ii != nil && ii.Type(w.lang) == "initialized_identifier" {
					for _, kid := range ii.Children() {
						if id := kid; id != nil && id.Type(w.lang) == "identifier" {
							names = append(names, id)
							break
						}
					}
				}
			}
		}
	}
	if typ == "" {
		typ = constructed
	}
	target := w.bindingScope(scope, w.scopes[scope].kind == shClass)
	if typ != "" || len(names) != 1 || !dartIsLocal(n, w.lang) {
		from = 0 // only an untyped local of a function has a producer
	}
	for _, name := range names {
		if _, done := w.declared[name.StartByte()]; done {
			continue
		}
		w.declared[name.StartByte()] = struct{}{}
		w.bindFrom(target, w.text(name), typ, from)
		if w.scopes[target].kind == shClass {
			w.bindField(w.scopes[target].name, w.text(name), typ)
		}
	}
}

// elixirClauseHead reports whether the call that begins at start is the head of
// a definition or the subject of a typespec: the word before it is `def`,
// `defp`, `@spec` and the like. The grammar reads both as calls, and a function
// would otherwise call itself from the line that declares it.
func elixirClauseHead(src []byte, start int) bool {
	i := start
	for i > 0 && (src[i-1] == ' ' || src[i-1] == '\t') {
		i--
	}
	end := i
	for i > 0 && (src[i-1] == '_' || src[i-1] >= 'a' && src[i-1] <= 'z' || src[i-1] >= 'A' && src[i-1] <= 'Z' || src[i-1] >= '0' && src[i-1] <= '9') {
		i--
	}
	switch string(src[i:end]) {
	case "def", "defp", "defmacro", "defmacrop", "defguard", "defguardp", "defdelegate",
		"spec", "callback", "macrocallback", "type", "typep", "opaque":
		return true
	}
	return false
}

// kotlinHasValOrVar reports whether a constructor parameter declares a property.
func kotlinHasValOrVar(n *ts.Node, w *shWalker) bool {
	for _, kid := range n.Children() {
		if c := kid; c != nil && c.Type(w.lang) == "binding_pattern_kind" {
			return true
		}
	}
	return false
}

// kotlinStatedType returns the type a Kotlin parameter, constructor property or
// local states after its colon, or nil. Kotlin hangs it as an unlabelled child:
// of the declaration itself for a parameter, of its variable_declaration for a
// val or var.
func (w *shWalker) kotlinStatedType(n *ts.Node) *ts.Node {
	holder := n
	if n.Type(w.lang) == "property_declaration" {
		holder = nil
		for _, kid := range n.Children() {
			if c := kid; c != nil && c.Type(w.lang) == "variable_declaration" {
				holder = c
				break
			}
		}
		if holder == nil {
			return nil
		}
	}
	for _, c := range holder.Children() {
		if c == nil {
			continue
		}
		if t := c.Type(w.lang); t == "user_type" || t == "nullable_type" {
			return c
		}
	}
	return nil
}

// isConstDeclarator reports whether a JavaScript or TypeScript declarator is
// one of a `const` declaration.
func (w *shWalker) isConstDeclarator(n *ts.Node) bool {
	if n.Type(w.lang) != "variable_declarator" {
		return false
	}
	p := n.Parent()
	if p == nil || p.Type(w.lang) != "lexical_declaration" || p.ChildCount() == 0 {
		return false
	}
	first := p.Child(0)
	return first != nil && w.text(first) == "const"
}

// dartIsLocal reports whether a Dart declaration is inside a function body. Dart's
// signature and body are siblings, so the walk has no function scope to ask.
func dartIsLocal(n *ts.Node, lang *ts.Language) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Type(lang) {
		case "block", "function_body":
			return true
		case "class_body", "program":
			return false
		}
	}
	return false
}

// rubyPathPrefix returns the namespaces a Ruby `class A::B::C` or
// `module A::B` names in front of the type it declares ([A B]), and nil for a
// plain name or another language.
func (w *shWalker) rubyPathPrefix(n *ts.Node) []string {
	if w.language != "ruby" {
		return nil
	}
	name := w.field(n, "name")
	if name == nil || name.Type(w.lang) != "scope_resolution" {
		return nil
	}
	parts := strings.Split(strings.TrimPrefix(w.text(name), "::"), "::")
	if len(parts) < 2 {
		return nil
	}
	out := make([]string, 0, len(parts)-1)
	for _, p := range parts[:len(parts)-1] {
		if p = strings.TrimSpace(p); p == "" || !isIdentifier(p) {
			return nil
		}
		out = append(out, p)
	}
	return out
}

// turbofishCall reports whether text, which follows a `::`, is a type argument
// list and then the opening parenthesis of a call: `<Foo<u8>>(x)`.
func turbofishCall(text []byte) bool {
	if len(text) == 0 || text[0] != '<' {
		return false
	}
	depth := 0
	for i, c := range text {
		switch c {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				rest := text[i+1:]
				j := 0
				for j < len(rest) && (rest[j] == ' ' || rest[j] == '\t' || rest[j] == '\r' || rest[j] == '\n') {
					j++
				}
				return j < len(rest) && rest[j] == '('
			}
		case ';', '{', '}':
			return false
		}
	}
	return false
}

// pathWrapperName returns the wrapper a written path names when it is a path to
// one of Rust's smart pointers (`std::sync::Arc`, `alloc::boxed::Box`), "" for
// anything else. A bare `Arc` is looked up as it is.
func pathWrapperName(outer string) string {
	i := strings.LastIndex(outer, "::")
	if i < 0 {
		return ""
	}
	switch last := outer[i+2:]; last {
	case "Box", "Rc", "Arc":
		return last
	}
	return ""
}
