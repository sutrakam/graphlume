package infer

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # A21 — the deferred pass for inherited method dispatch
//
// A call to a method a type INHERITS cannot be bound by the tiers in pick().
// `payment.settle()` where Payment extends BasePayment and only BasePayment
// declares settle: tier 2 asks whether a candidate is OWNED by Payment, the
// answer is no for every candidate, and the reference ends up ambiguous. The
// evidence needed — that Payment IS a BasePayment — is an EXTENDS edge, and
// until internal/parse began emitting inheritance and interface references
// there were none in the heuristic index to consult.
//
// Why this is a SECOND PASS and not another tier. The ancestry chain is itself
// built out of resolved references: an EXTENDS reference from Payment to
// BasePayment is bound by the same loop that is binding this call. The set of
// supertype edges therefore GROWS while resolution runs, and a tier consulting
// it mid-loop would answer differently depending on which file was resolved
// first — the same repository indexed twice would produce different edges. A
// reference that needs ancestry is instead PARKED, and drained by
// ResolveDeferred once the loop is over and the hierarchy has stopped moving.
//
// What this pass deliberately does NOT do, and why. It never revisits a
// reference that pass one BOUND, only ones it refused. That keeps it strictly
// additive: it can turn "no edge" into "an edge or a recorded ambiguity", and
// it can do nothing else. The two guards recorded above ResolveFile were both
// rejected on measurement because they changed which references resolved — A19 in particular
// lost 2.4pp of high-tier precision not by emitting wrong edges directly but by
// SHRINKING candidate sets until honest ambiguity tipped into confident wrong
// answers. A pass that only ever looks at references already recorded as
// ambiguous cannot repeat that mistake: there is no ambiguity left for it to
// destroy.

// MaxAncestryDepth bounds how far up a hierarchy the walk will look.
//
// It is a termination guarantee first and a precision knob second. The cycle
// guard in inheritedBinding already stops A -> B -> A, but a heuristic index
// can also produce a long chain of DISTINCT types that is simply wrong, and
// walking it costs work per deferred reference. Eight also comfortably exceeds
// real hierarchies: a Java framework class four or five levels below Object is
// deep, and by depth two this pass is already reporting Low confidence, so
// nothing above the cap would carry weight worth having.
const MaxAncestryDepth = 8

// deferChunk is how many parked references are drained at once.
//
// The drain asks for candidates and supertypes in bulk, and both requests are
// proportional to the chunk. Draining the whole queue in one request would put
// every deferred name resident at once, which is the unbounded accumulation
// this pipeline has already been bitten by. 512 keeps each round trip
// worthwhile while keeping the working set flat.
const deferChunk = 512

// MaxDeferred bounds the parked queue.
//
// Each entry is small, but "small times unbounded" is how resolution peaked at
// 6.5 GB once before. Past the cap a reference simply keeps the outcome pass
// one gave it. Which references are dropped is deterministic — the queue fills
// in reference order — so this bounds memory without making output depend on
// anything but the input.
const MaxDeferred = 200_000

// Ancestry supplies the supertypes of a named type.
//
// Declared HERE, at the consumer, for the reason internal/context/ports.go
// records: this package must depend on an abstraction, never on the registry's
// concrete type. One method, taking a batch and returning a lookup, because
// that is the single question this pass needs answered and a port a fake cannot
// cheaply implement has stopped being a test aid.
//
// Contract:
//   - Keys in the returned map are the requested names, VERBATIM. A type with
//     no supertypes may be absent or present with an empty slice; the two mean
//     the same thing.
//   - Each slice is ordered DETERMINISTICALLY for a given index. This pass
//     never iterates the map — it indexes it by a name from a slice it
//     controls — but it does walk the slices, and two ancestors at the same
//     depth must be seen in the same order on every run.
//   - "Supertypes" means both channels: a superclass (EXTENDS) and an
//     implemented interface (IMPLEMENTS). A method reached through either is
//     inherited as far as a call site is concerned.
//
// No compile-time `var _ Ancestry = ...` proof is asserted here: nothing in
// the registry answers this question yet, and manufacturing an adapter in this
// package would be exactly the dependency the port exists to avoid. Until a
// caller supplies one, the pass is inert — see ResolveDeferred.
type Ancestry interface {
	Supertypes(ctx context.Context, types []string) (map[string][]string, error)
}

// deferredRef is a reference parked for the second pass.
//
// It carries COPIES of everything the drain needs, and in particular srcID,
// resolved from the file's symbols at the moment it was parked.
// registry.EachFilePageWithRefs states that a FileRefs must not be retained
// beyond the callback, so holding the reference and looking its enclosing
// symbol up later is not available: by drain time that slice belongs to another
// page.
type deferredRef struct {
	refID    int64
	name     string
	kind     string
	receiver string
	// prepended names the modules a Ruby class prepends, for a `super` in one of
	// its own methods: they are ancestors that come before the class.
	prepended []string
	// spec is the referencing file's language strategy, carried rather than
	// re-selected at drain time for the same reason srcID is: by then the
	// FileRefs this came from belongs to another page.
	spec     LanguageSpec
	filePath string
	line     int
	col      int
	srcID    int64
	hasSrc   bool

	// args is the call's argument count, which chooses among overloads of an
	// extension function an ancestor declares (kotlinext.go).
	args model.Arity
	// typeArgs is the reference's TypeArgs: a Swift call's argument labels.
	typeArgs string

	// ceiling, where set, caps what the drain binds the reference at: the
	// receiver's type rests on another binding (a chain, kotlinext.go), and the
	// edge is no more confident than that one. via is said after the reason.
	ceiling model.Confidence
	via     string

	// pending are the references of the calls the receiver's type was read
	// through that were themselves parked, each assumed to return its own
	// receiver (kotlinext.go). The drain binds them first, being earlier in
	// the queue; the reference is bound only if each was bound to a function
	// that does, and no more confidently than they were.
	pending []int64

	// static is true when the receiver's class is STATED by the source rather
	// than read off a token: see static.go. receiver then holds that class's
	// name, and ownership up the chain is decided by qualified name alone.
	static bool
	// fallback is what the pass-one tiers answered for a static reference, and
	// hasFallback whether they answered at all. It is what the reference is
	// bound to when the hierarchy has nothing to say.
	fallback    candidate
	hasFallback bool

	// orUnresolved says what to record when neither the ancestors nor a
	// fallback bind the reference: unresolved, where the rule that parked it
	// had already established that nothing else could. Without it the
	// reference keeps the ambiguous outcome it was parked with.
	orUnresolved bool

	// settledFallback, where set, replaces fallback when the hierarchy has
	// nothing to say. fallback is still what a call on this one's result reads
	// in pass one. Kotlin: a bare call bound by name to an extension on a type
	// `this` is not shown to be (kotlinext.go) is high if an ancestor is that
	// type, and medium if none is.
	settledFallback *candidate

	// named and overriders are set for a binding made by a receiver's name
	// (override.go): named is the type the name pointed at, and overriders the
	// other types that declare the same member. The drain asks whether any of
	// them descends from named. receiver is then named, and fallback is the
	// binding to emit.
	named      string
	overriders []string

	// classFile is, for a static reference, the file that declares the
	// receiver's class. A class may extend one of its own name from another
	// module (flask's `class Blueprint(SansioBlueprint)`), and the walk, which
	// goes by name, tells the two apart by file.
	classFile string
}

// deferInherited parks a reference pass one refused, if ancestry could
// plausibly settle it.
//
// Called only from the AMBIGUOUS arms of ResolveFile. An unresolved reference —
// one whose name matches nothing indexed at all — is not parked: no ancestor
// can define a method the repository does not contain, so walking for it would
// be work with no reachable outcome.
func (r *Resolver) deferInherited(
	spec LanguageSpec,
	fr registry.FileRefs,
	ref registry.Reference,
	stats *Stats,
) {
	if r.ancestry == nil || !receiverNamesAType(spec, ref.Receiver) {
		return
	}
	if len(r.deferred) >= MaxDeferred {
		return
	}
	d := deferredRef{
		refID:    ref.ID,
		name:     ref.Name,
		kind:     ref.Kind,
		receiver: strings.TrimPrefix(ref.Receiver, "*"),
		spec:     spec,
		filePath: fr.Path,
		line:     ref.Line,
		col:      ref.Col,
	}
	d.srcID, d.hasSrc = callerOfRef(fr, ref)
	r.park(d)
	stats.Deferred++
}

// park queues a reference for ResolveDeferred.
func (r *Resolver) park(d deferredRef) {
	if r.parked == nil {
		r.parked = map[int64]bool{}
	}
	r.parked[d.refID] = true
	r.deferred = append(r.deferred, d)
}

// Parked reports whether the reference waits for ResolveDeferred. The caller
// holds such a reference's pass-one outcome until that pass has run: written
// before it, a crash in between leaves the reference looking decided, and no
// later `resolve` looks at it again.
func (r *Resolver) Parked(refID int64) bool { return r.parked[refID] }

// deferStatic parks a reference whose receiver's class is known and does not
// declare the method, and reports whether it did.
//
// # Why these are parked even when pass one could bind them
//
// deferInherited above parks only what pass one REFUSED, and says why: a pass
// that revisits bound references can change answers. This one parks a
// reference pass one could have bound, and the difference is what is known.
// There the receiver is a token; here it is a class, and "the class does not
// declare `save`" is a fact that makes every candidate the tiers can offer —
// the only `save` in the file, the only one in an imported module — a
// candidate for a DIFFERENT class unless that class is an ancestor. Whether it
// is an ancestor is exactly what cannot be asked until every file's
// inheritance has been bound.
//
// So the tiers' answer is carried along as a FALLBACK rather than emitted, and
// ResolveDeferred uses it in the two cases where it is still the best
// evidence: the hierarchy agrees with it, or the hierarchy is silent. Nothing
// is lost by waiting; a reference the queue has no room for is simply bound
// now, the way it always was.
func (r *Resolver) deferStatic(
	spec LanguageSpec,
	fr registry.FileRefs,
	ref registry.Reference,
	sr staticReceiver,
	fallback candidate,
	hasFallback bool,
	stats *Stats,
) bool {
	if r.ancestry == nil || len(r.deferred) >= MaxDeferred {
		return false
	}
	d := deferredRef{
		refID:       ref.ID,
		name:        ref.Name,
		kind:        ref.Kind,
		receiver:    sr.class,
		spec:        spec,
		filePath:    fr.Path,
		line:        ref.Line,
		col:         ref.Col,
		args:        ref.ArgCount,
		typeArgs:    ref.TypeArgs,
		static:      true,
		fallback:    fallback,
		hasFallback: hasFallback,
		classFile:   sr.filePath,
	}
	d.srcID, d.hasSrc = callerOfRef(fr, ref)
	r.park(d)
	stats.Deferred++
	return true
}

// receiverNamesAType reports whether a captured receiver may be treated as the
// NAME OF A TYPE, which is the premise the whole ancestry walk rests on.
//
// Reads LanguageSpec.ReceiverDenotesType, the field that records which languages
// have the parser rewrite a receiver to its declared type (see varTypeQueries
// in internal/parse/queries.go). Elsewhere the receiver is a VARIABLE name, and
// asking "what does `s` extend" is not a type question at all — it is the same
// mis-inference A16 laundered into facts, one indirection earlier.
//
// The length floor and the self-name exclusion come from the same spec, through
// LanguageSpec.namesAType, for the reason they exist in strictReceiverMatch: at
// repository scale, short identifiers collide with real type names by accident.
//
// `this.settle()` calling an inherited method is the single most common shape
// of this problem in Java, and it is deliberately NOT handled: the receiver
// names no type, and recovering the enclosing CLASS from a reference's
// enclosing symbol (which is the method) is a separate piece of evidence this
// pass does not have. Recorded as a known gap rather than guessed at.
func receiverNamesAType(spec LanguageSpec, receiver string) bool {
	return spec.namesAType(receiver) && spec.ReceiverDenotesType
}

// Deferred reports how many references are parked awaiting the second pass.
func (r *Resolver) Deferred() int { return len(r.deferred) }

// ResolveDeferred drains the parked references once inheritance edges exist.
//
// Call it after the last ResolveFile of a run and write what it returns exactly
// as ResolveFile's output is written: the outcomes UPDATE rows pass one already
// wrote (registry.MarkResolutions is an update keyed by reference id), so a
// reference recorded ambiguous and later bound here ends up resolved.
//
// Inert in two ways, both of which matter. With no Ancestry supplied nothing is
// ever parked, so a caller that has not been wired up is byte-for-byte
// unchanged. With an Ancestry that reports no supertypes — a repository with no
// inheritance, or a language whose queries emit none — the queue drains to
// nothing: no edges, no outcomes, no stat movement.
//
// Determinism. The queue is a slice in reference order and is chunked in that
// order; supertype lists are walked as slices; every map here is indexed by a
// key taken from a slice this pass controls and is never ranged over. Same
// index in, same edges out, in the same order.
func (r *Resolver) ResolveDeferred(ctx context.Context, stats *Stats) ([]model.Edge, []registry.RefOutcome, error) {
	queued := r.deferred
	r.deferred, r.parked = nil, nil
	r.drained = nil
	defer func() { r.drained = nil }()
	// What an earlier drain learned about the hierarchy is not carried into
	// this one: edges may have been written in between.
	r.supertypes = nil
	r.interfaces, r.traits = nil, nil
	defer func() { r.supertypes, r.interfaces, r.traits = nil, nil, nil }()

	if r.ancestry == nil || len(queued) == 0 {
		return nil, nil, nil
	}

	edges := make([]model.Edge, 0, len(queued)/4)
	outcomes := make([]registry.RefOutcome, 0, len(queued)/4)

	for start := 0; start < len(queued); start += deferChunk {
		end := start + deferChunk
		if end > len(queued) {
			end = len(queued)
		}
		if err := r.drainChunk(ctx, queued[start:end], stats, &edges, &outcomes); err != nil {
			return nil, nil, err
		}
	}
	return edges, outcomes, nil
}

// drainChunk resolves one bounded slice of the parked queue.
func (r *Resolver) drainChunk(
	ctx context.Context,
	chunk []deferredRef,
	stats *Stats,
	edges *[]model.Edge,
	outcomes *[]registry.RefOutcome,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	symbols, err := r.candidates.Candidates(ctx, deferredNames(chunk))
	if err != nil {
		return fmt.Errorf("candidates for deferred references: %w", err)
	}
	known, err := r.ancestryClosure(ctx, chunk)
	if err != nil {
		return err
	}

	cut := r.cutNames(symbols)
	for _, d := range chunk {
		cands := symbols[d.name]
		if len(cands) == 0 {
			continue
		}
		if cut[d.name] {
			// The member's definitions were cut at the source's window, so the
			// ancestor that declares it may be among the rows never read, and
			// a nearer override with it. Pass one's outcome stands.
			stats.CapTruncated++
			continue
		}
		var best candidate
		var ok, ambiguous bool
		fromAncestry := false
		if d.named != "" {
			// A binding the receiver's name made, held until the hierarchy
			// could say whether a subtype overrides the member.
			best, ok = settleOverride(d, known), true
		} else {
			best, ok, ambiguous = inheritedBinding(d, cands, known, r.ancestorKind(ctx))
			if !ok && !ambiguous && d.static && d.spec.Calls.ExtensionCalls {
				best, ok = extensionBinding(d, cands, known)
			}
			fromAncestry = ok
		}
		if d.static {
			best, ok, ambiguous = settleStatic(d, best, ok, ambiguous)
			fromAncestry = fromAncestry && ok
		}
		if ok && fromAncestry && d.ceiling != "" {
			best.confidence = weaker(best.confidence, d.ceiling)
			best.reason += d.via
		}
		if ok && len(d.pending) > 0 {
			best, ok = r.settlePending(d, best)
			ambiguous = ambiguous && ok
		}
		if ok && !ambiguous && d.spec.Calls.ExtensionCalls {
			r.noteDrained(d.refID, best, cands)
		}

		if ambiguous {
			// Two ancestors define the same method and nothing here can say
			// which one this call reaches. That is a FACT about the hierarchy,
			// and recording it is the whole lesson of the two rejected guards:
			// picking one would be a coin flip presented as a resolution.
			stats.InheritedAmbiguous++
			*outcomes = append(*outcomes, registry.RefOutcome{
				RefID: d.refID, Resolution: registry.ResolutionAmbiguous})
			continue
		}
		if !ok || !best.confidence.AtLeast(r.opts.MinConfidence) {
			// No ancestor defines it, or the binding is weaker than the caller
			// accepts. Pass one's outcome stands — unless the rule that parked
			// the reference had already established that nothing else could
			// bind it, in which case it is unresolved rather than ambiguous.
			if d.orUnresolved {
				stats.Ambiguous--
				stats.Unresolved++
				*outcomes = append(*outcomes, registry.RefOutcome{
					RefID: d.refID, Resolution: registry.ResolutionUnresolved})
			}
			continue
		}

		// Pass one counted this reference as ambiguous; it is now resolved.
		// Keeping the totals consistent matters because resolution precision is
		// published from them.
		stats.Ambiguous--
		stats.Resolved++
		if fromAncestry {
			stats.Inherited++
		}
		if stats.ByConfidence == nil {
			stats.ByConfidence = map[model.Confidence]int64{}
		}
		stats.ByConfidence[best.confidence]++

		*outcomes = append(*outcomes, registry.RefOutcome{
			RefID:      d.refID,
			SymbolID:   best.entry.ID,
			Resolution: registry.ResolutionResolved,
		})

		if !d.hasSrc {
			// Same rule ResolveFile applies: a reference outside any indexed
			// symbol has no meaningful source to hang an edge on.
			continue
		}
		kind := edgeKindFor(d.kind)
		if kind == model.EdgeCalls && isConstructible(best.entry) {
			// The rule ResolveFile applies to a call bound to a type. A bare
			// `Item(...)` written in a class is parked here whenever the
			// repository declares a member named Item (a Dart or Kotlin
			// constructor is indexed under its class's name), and without this
			// it came out as a CALL of the class.
			kind = model.EdgeInstantiates
			if d.spec.Calls.CallConverts && !isConstruction(d.kind) {
				kind = model.EdgeReferences
			} else {
				stats.Instantiations++
			}
		}
		*edges = append(*edges, model.Edge{
			SrcID:      d.srcID,
			DstID:      best.entry.ID,
			Kind:       kind,
			Confidence: best.confidence,
			Evidence: model.Evidence{
				FilePath: d.filePath,
				Range: model.Range{
					Start: model.Position{Line: d.line, Col: d.col},
					End:   model.Position{Line: d.line, Col: d.col},
				},
				Source: model.SourceSourceCode,
				Detail: best.reason,
			},
		})
		stats.Edges++
		if kind == model.EdgeInstantiates {
			ref := registry.Reference{ArgCount: d.args, TypeArgs: d.typeArgs}
			if init, found := r.swiftInitialiser(ctx, d.spec, ref, d.filePath, best, symbols[best.entry.Name]); found {
				e := (*edges)[len(*edges)-1]
				e.DstID, e.Kind, e.Confidence, e.Evidence.Detail = init.entry.ID, model.EdgeCalls, init.confidence, init.reason
				*edges = append(*edges, e)
				stats.Edges++
			}
		}
	}
	return nil
}

// maxSupertypeMemo bounds how many types' supertypes one drain remembers.
//
// The memo is keyed by type name, so it is bounded by how many distinct types a
// repository's parked references reach — thousands, not millions — but "small
// times unbounded" is the reasoning MaxDeferred already refuses, so it has a
// ceiling too. Past it the memo is dropped and rebuilt, which costs queries and
// changes no answer.
const maxSupertypeMemo = 100_000

// ancestryClosure walks the hierarchy above a chunk's receivers, breadth first,
// one batched request per level.
//
// Level by level rather than per reference on purpose: a per-reference walk is
// up to MaxAncestryDepth round trips PER REFERENCE, which is the per-reference
// query pattern the preloaded symbol index existed to avoid. This is at most
// MaxAncestryDepth requests for the entire chunk, after which every walk is
// local map lookups.
//
// And usually far fewer, because what one chunk learned the next does not ask
// again. The hierarchy cannot change during a drain — ResolveDeferred runs
// after every inheritance edge is written — so a type's supertypes are fetched
// once per drain and remembered. That stopped being an optimisation when static
// receivers arrived: a Python repository parks every `self.method()` its class
// inherits, tens of thousands of references that between them name a few
// hundred classes, and asking for the same `TestCase` ancestry once per chunk
// was most of the pass. The memo changes how often the registry is asked and
// nothing else: each chunk still walks outward from its own receivers, to the
// same depth, over the same answers.
//
// Names are kept EXACTLY as written. Folding them to lower case
// would make `Meta` and `meta` one type: whichever was asked about first
// would answer for both, and a class whose lower-cased name some other reference
// had already asked about — and found nothing for — would lose its ancestors. The
// registry matches a type by its exact name, the port returns the requested
// names verbatim, and a type name is an identifier; nothing on either side of
// this map ever wanted the fold.
//
// A name the registry reports no supertypes for is recorded with a nil slice,
// so it is treated as "walked, has no supertypes" and never requested twice. A
// name still on the frontier when the depth cap is reached is not asked about;
// if nothing else has asked, it is ABSENT, which the per-reference walk reads
// as "not walked" and stops at — unknown, rather than asserted empty.
func (r *Resolver) ancestryClosure(ctx context.Context, chunk []deferredRef) (map[string][]string, error) {
	if r.supertypes == nil || len(r.supertypes) > maxSupertypeMemo {
		r.supertypes = make(map[string][]string, len(chunk))
	}
	known := r.supertypes
	visited := make(map[string]struct{}, len(chunk))

	// The frontier is a SLICE, in first-appearance order, so the requests this
	// makes and the order supertypes are discovered in do not depend on map
	// iteration.
	var frontier []string
	for _, d := range chunk {
		for _, key := range append([]string{d.receiver}, d.overriders...) {
			if _, dup := visited[key]; dup {
				continue
			}
			visited[key] = struct{}{}
			frontier = append(frontier, key)
		}
	}

	for depth := 0; depth < MaxAncestryDepth && len(frontier) > 0; depth++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var ask []string
		for _, name := range frontier {
			if _, walked := known[name]; !walked {
				ask = append(ask, name)
			}
		}
		if len(ask) > 0 {
			sup, err := r.ancestry.Supertypes(ctx, ask)
			if err != nil {
				return nil, fmt.Errorf("supertypes at depth %d: %w", depth, err)
			}
			for _, name := range ask {
				known[name] = sup[name]
			}
		}
		var next []string
		for _, name := range frontier {
			for _, p := range known[name] {
				if p == "" {
					continue
				}
				key := p
				if _, seen := visited[key]; seen {
					continue
				}
				visited[key] = struct{}{}
				next = append(next, p)
			}
		}
		frontier = next
	}
	return known, nil
}

// inheritedBinding finds the nearest ancestor of the receiver that defines the
// referenced method.
//
// Reports (binding, found, ambiguous). Ambiguous wins over found: if the
// nearest level that defines the method defines it TWICE, there is no answer
// to give.
//
// # Nearest wins, and why that is not a guess
//
// A method found at depth 1 beats one at depth 2 without ambiguity being
// recorded, because that is what the languages themselves specify: a subclass
// override shadows its parent's definition, so the nearest declaration IS the
// one a call reaches. Two definitions at the SAME depth — a superclass and an
// implemented interface, or two interfaces — have no such rule to appeal to,
// and that is the case reported as ambiguous.
//
// # Termination
//
// Two independent bounds, because either alone can be defeated. `seen` holds
// every type already visited, so a cycle (A extends B extends A, which a
// heuristic index absolutely can produce) revisits nothing and the frontier
// empties. MaxAncestryDepth bounds the acyclic case, where a wrong chain can be
// long without ever repeating.
func inheritedBinding(
	d deferredRef,
	cands []registry.SymbolIndexEntry,
	known map[string][]string,
	kindOf func(name string) (iface, trait bool),
) (candidate, bool, bool) {
	isInterface := func(name string) bool { i, _ := kindOf(name); return i }
	if kindOf == nil {
		isInterface = nil
	}
	seen := map[string]struct{}{d.receiver: {}}
	frontier := []string{d.receiver}
	// declaration is what an interface at a nearer level declared, held while
	// the walk looks further up for a class that implements it. See below.
	var declaration candidate
	haveDeclaration := false

	// selfNamed is set when the receiver's class extends a class of its own
	// name declared elsewhere: `class Blueprint(SansioBlueprint)`, whose base
	// is sansio's Blueprint. A type cannot extend itself, so at depth 1 that
	// name is the parent, not a cycle; its members outside the class's own
	// file are the parent's.
	selfNamed := false
	for depth := 1; depth <= MaxAncestryDepth && len(frontier) > 0; depth++ {
		var next []string
		for _, t := range frontier {
			for _, p := range known[t] {
				if p == "" || depth == 1 && slices.Contains(d.prepended, p) {
					continue
				}
				key := p
				if _, dup := seen[key]; dup {
					if depth == 1 && key == d.receiver && d.static && d.classFile != "" && !selfNamed {
						selfNamed = true
						next = append(next, p)
					}
					continue
				}
				seen[key] = struct{}{}
				next = append(next, p)
			}
		}
		if len(next) == 0 {
			if haveDeclaration {
				return declaration, true, false
			}
			return candidate{}, false, false
		}

		// Which candidates does an ancestor at THIS depth own? The ownership
		// test is receiverMatches — the same validated one tier 2 uses, whole
		// segments and exact suffixes, never containment — asked of the ancestor
		// instead of the receiver. Reusing it is the point: the ancestry walk
		// changes WHICH type is asked about, not how loosely the answer is
		// accepted.
		var owners []registry.SymbolIndexEntry
		var ownerNames []string
		for _, anc := range next {
			for _, c := range cands {
				if c.Private && inheritsNoPrivate[d.spec.Name] {
					// A private member is not inherited: a subclass's call
					// reaches the next definition up, an interface's default
					// for one, and never the base class's own helper.
					continue
				}
				if selfNamed && depth == 1 && anc == d.receiver && c.FilePath == d.classFile {
					// The class's own member, not its namesake parent's.
					continue
				}
				if !ancestorOwns(d, anc, c) || containsID(owners, c.ID) {
					// Deduplicated by symbol id: one definition matched through
					// two ancestor names (or through both the qualified-name and
					// the file-name channel) is ONE definition, not a conflict.
					continue
				}
				owners = append(owners, c)
				ownerNames = append(ownerNames, anc)
			}
		}

		// The namesake parent is a direct base; the other supertypes the name
		// answers at this depth may be its own bases, which the walk by name
		// cannot place. Where it defines the member, it is the one reached.
		if selfNamed && depth == 1 {
			var direct []registry.SymbolIndexEntry
			var directNames []string
			for i, o := range owners {
				if ownerNames[i] == d.receiver {
					direct = append(direct, o)
					directNames = append(directNames, ownerNames[i])
				}
			}
			if len(direct) > 0 {
				owners, ownerNames = direct, directNames
			}
		}

		// # PHP: a trait's method overrides an inherited one
		//
		// A class's own methods come first, then the methods of the traits it
		// uses, then the parent's. `class C extends B { use T; }` calling
		// `$this->m()` reaches T::m, though B declares m too and both are one
		// level up: a `use` is recorded as an EXTENDS edge, like the parent.
		// Where an owner at this level is a trait, the traits are the owners.
		//
		// Ruby orders a class's ancestors the same way: the modules it includes
		// come before its superclass, so `class Error < Base; include
		// PrecomputedContentTypes` calling `super` in initialize reaches the
		// module's.
		if kindOf != nil && (d.spec.Name == "php" || d.spec.Name == "ruby") && len(owners) > 1 {
			var traits []registry.SymbolIndexEntry
			var traitNames []string
			for i, o := range owners {
				if _, trait := kindOf(ownerNames[i]); trait {
					traits = append(traits, o)
					traitNames = append(traitNames, ownerNames[i])
				}
			}
			if len(traits) > 0 {
				owners, ownerNames = traits, traitNames
			}
		}

		// # An implementation beats a declaration
		//
		// An interface only DECLARES a member; a class in the same ancestry
		// that defines it is what a call runs. `Cart extends Order implements
		// Describable` calling `$this->describe()` reaches Order's (or its
		// parent's) describe, and stopping at the nearer level bound the call to
		// the interface's declaration. So an interface's owner does not end the
		// walk: it is held, and a class owner at this level or further up
		// replaces it. Only when no class defines the member does the
		// declaration stand, as before. Two classes at one level are still
		// ambiguous: the rule only ever discards a declaration.
		if isInterface != nil {
			var classes []registry.SymbolIndexEntry
			var classNames []string
			for i, o := range owners {
				if !isInterface(ownerNames[i]) {
					classes = append(classes, o)
					classNames = append(classNames, ownerNames[i])
				}
			}
			if len(classes) != len(owners) {
				if len(classes) == 0 {
					// Only interfaces here: the nearest declaration is the one
					// held, a farther one never replaces it.
					if len(owners) == 1 && !haveDeclaration {
						declaration = candidate{
							entry:      owners[0],
							confidence: inheritedConfidence(d, depth),
							reason: fmt.Sprintf(
								"not defined on %s; defined on %s, %d level(s) up its inheritance chain",
								d.receiver, ownerNames[0], depth),
						}
						haveDeclaration = true
						frontier = next
						continue
					}
					if haveDeclaration {
						frontier = next
						continue
					}
				} else {
					owners, ownerNames = classes, classNames
				}
			}
		}

		if d.spec.Name == "objc" && len(owners) > 1 {
			owners, ownerNames = objcDefinitionsOverDeclarations(owners, ownerNames)
		}
		if len(owners) > 1 {
			if best, ok := ancestorOverloads(d, owners, ownerNames, depth); ok {
				return best, true, false
			}
		}
		switch len(owners) {
		case 0:
			frontier = next
		case 1:
			return candidate{
				entry:      owners[0],
				confidence: inheritedConfidence(d, depth),
				reason: fmt.Sprintf(
					"not defined on %s; defined on %s, %d level(s) up its inheritance chain",
					d.receiver, ownerNames[0], depth),
			}, true, false
		default:
			return candidate{}, false, true
		}
	}
	if haveDeclaration {
		return declaration, true, false
	}
	return candidate{}, false, false
}

// inheritsNoPrivate are the languages in which a private member is not
// inherited, and whose parser reads `private` (internal/parse/private.go). C#
// is left out only where a partial class could span files, which the ancestor
// walk never crosses: a private member is still not a subclass's.
var inheritsNoPrivate = map[string]bool{"java": true, "c_sharp": true, "kotlin": true, "php": true}

// ancestorOwns reports whether an ancestor declares a candidate.
//
// For a static reference the test is the qualified name and nothing else: an
// ancestor is a class, and a class owns exactly the members qualified by it.
// receiverMatches' second channel — a candidate in a file NAMED for the
// receiver — exists for languages whose qualified names carry no owner, and
// here it would let a module-level `save` in `basemodel.py` pass for a method
// of BaseModel.
func ancestorOwns(d deferredRef, ancestor string, c registry.SymbolIndexEntry) bool {
	if d.static {
		owner, ok := memberOwner(c)
		// Or a Kotlin extension function declared on the ancestor
		// (kotlinext.go): `fun TestCommand.parse()` called on a subclass.
		return ok && owner == ancestor || extendsAncestor(d.spec, ancestor, c)
	}
	return receiverMatches(d.spec, ancestor, c)
}

// settleStatic decides a static reference from what its hierarchy said and
// what the pass-one tiers had answered.
//
// Three cases, and the order is the rule:
//
//   - the hierarchy names a definition. It wins, whether the name alone
//     pointed at the same one, at another, or at none: the name was choosing
//     among spellings, and the class is known;
//   - the hierarchy is silent or split — no indexed ancestor declares it, or
//     two at one depth do. What the name alone answered stands, at the lower
//     confidence a name-only binding carries, which is what keeps a base class
//     outside the repository from costing an edge that was being found;
//   - neither has an answer. The reference stays as pass one recorded it.
func settleStatic(d deferredRef, inherited candidate, found, split bool) (candidate, bool, bool) {
	switch {
	case found:
		return inherited, true, false
	case d.hasFallback && d.settledFallback != nil:
		return *d.settledFallback, true, false
	case d.hasFallback:
		return d.fallback, true, false
	default:
		return candidate{}, false, split
	}
}

// inheritedConfidence is what a binding through N levels of inheritance earns.
//
// # Where the receiver is a token: never High, at any depth
//
// High in this package means the evidence constrained the TYPE as well as the
// name — a definition in the same file, an owner the candidate's qualified name
// actually carries, a package the file DECLARED it imports. An inherited
// binding made from a receiver TOKEN has neither. It rests on two inferences
// stacked: that the token names the type it appears to, and that a chain of
// EXTENDS/IMPLEMENTS edges — themselves produced by this same heuristic
// resolver, not by a compiler — is correct end to end. Publishing that as High
// would claim more than the evidence supports, which is the one thing the
// package doc forbids outright.
//
// Depth 1 earns Medium: a single inheritance step, and the method is not
// declared on the receiver's own type, which is precisely the shape of ordinary
// inherited dispatch. It is capped there rather than raised because nothing
// here can see an override introduced by a type the index did not link, and
// nothing here confirms the receiver's STATIC type — an interface-typed
// variable named after its implementation is invisible to this pass.
//
// Depth 2 and beyond earns Low, and does not decay further because the
// confidence scale has no rung below it. Every additional level multiplies in
// another unverified EXTENDS edge and another chance that an intermediate type
// overrode the method with a definition the index never linked; by the second
// level the honest summary is already "weak signal, thresholdable", which is
// exactly what Low is defined to mean.
//
// # Where the receiver's class is stated: High, and that is a measurement
//
// The first of those two inferences is gone for a static reference: the class
// is the one the call is written in, or one the source names. What is left is
// the chain, and whether a chain this resolver built can be trusted is an
// empirical question rather than one to reason about — so it was measured,
// against scip-python 0.6.6, over every binding the hierarchy made:
//
//	repository   agreed with the compiler
//	django       6,650 of 6,714
//	scrapy         799 of   805
//	httpx           49 of    49
//	requests         7 of     7
//
// 99.1% over 7,575 bindings. An earlier cut of the same measurement separated
// one level up from two or more and found no decay with depth — on django
// 1,866 of 1,922 at one level and 1,984 of 1,993 beyond it — because a method
// found three levels up is a framework base class's, and those are not
// overridden by accident. That is above every figure docs/accuracy.md
// publishes for `high`, so this is where they are reported. The reasoning
// above still describes what could go wrong; the table says how often it does.
func inheritedConfidence(d deferredRef, depth int) model.Confidence {
	if d.static {
		return model.ConfidenceHigh
	}
	if depth <= 1 {
		return model.ConfidenceMedium
	}
	return model.ConfidenceLow
}

// containsID reports whether a symbol is already in a set.
//
// Linear over a slice rather than a map lookup: the sets here hold at most
// MaxCandidates entries, and a slice keeps the surrounding decision free of map
// iteration entirely.
func containsID(cs []registry.SymbolIndexEntry, id int64) bool {
	for _, c := range cs {
		if c.ID == id {
			return true
		}
	}
	return false
}

// deferredNames returns the distinct names a chunk references, in first
// appearance order — the same contract as distinctNames, over parked entries.
func deferredNames(chunk []deferredRef) []string {
	seen := make(map[string]struct{}, len(chunk))
	out := make([]string, 0, len(chunk))
	for _, d := range chunk {
		if _, dup := seen[d.name]; dup {
			continue
		}
		seen[d.name] = struct{}{}
		out = append(out, d.name)
	}
	return out
}

// ancestorKind answers, from the index, whether a type name is an interface
// and whether it is a trait.
//
// A name is an interface only when every type of that name the repository
// defines is one: two types sharing a name, one a class, are not told apart
// here, and the answer is then "no", which is what the walk did before it
// asked. A PHP trait is indexed as an interface and is not one: its methods
// are implementations, so it is reported as a trait and not an interface.
// Answers are kept for the length of one drain, like the hierarchy.
func (r *Resolver) ancestorKind(ctx context.Context) func(string) (iface, trait bool) {
	return func(name string) (bool, bool) {
		if v, ok := r.interfaces[name]; ok {
			return v && !r.traits[name], r.traits[name]
		}
		got, err := r.candidates.Candidates(ctx, []string{name})
		if err != nil {
			return false, false
		}
		iface, trait := false, false
		for _, c := range got[name] {
			if c.Kind == string(model.KindInterface) {
				iface = true
				trait = trait || c.Trait
			} else if c.Kind == string(model.KindPackage) && c.Language == "ruby" {
				// A Ruby module is mixed in, as a PHP trait is used: its
				// methods come before the superclass's.
				trait = true
			} else if isTypeKind(c.Kind) {
				iface, trait = false, false
				break
			}
		}
		if r.interfaces == nil {
			r.interfaces, r.traits = map[string]bool{}, map[string]bool{}
		}
		r.interfaces[name], r.traits[name] = iface, trait
		return iface && !trait, trait
	}
}

// extensionBinding finds, for a call on a value of a known class, the
// extension function of that name written beside the nearest class of its
// ancestry that has one. Kotlin writes `fun TestCommand.parse(...)` in the file
// that declares TestCommand, and a call on a subclass reaches the extension of
// the most specific receiver type, which is the nearest ancestor.
//
// The index does not record what an extension extends, so the file named after
// a class stands for it: the receiver itself first, then each level up. A level
// with the name in two files says nothing, and the walk stops there; a name
// written several times in one file (one per receiver type) is that file's.
// It never claims more than medium: that the extension is the one written
// beside the type is a convention of the language's code, not a statement it
// makes.
func extensionBinding(d deferredRef, cands []registry.SymbolIndexEntry, known map[string][]string) (candidate, bool) {
	var free []registry.SymbolIndexEntry
	for _, c := range cands {
		if !isCallableKind(c.Kind) {
			continue
		}
		if _, local := localScope(c); local {
			continue
		}
		if _, member := memberOwner(c); member {
			continue
		}
		free = append(free, c)
	}
	if len(free) == 0 {
		return candidate{}, false
	}
	seen := map[string]struct{}{d.receiver: {}}
	level := []string{d.receiver}
	for depth := 0; depth <= MaxAncestryDepth && len(level) > 0; depth++ {
		var owner registry.SymbolIndexEntry
		var found bool
		for _, c := range free {
			stem := strings.TrimSuffix(path.Base(c.FilePath), path.Ext(c.FilePath))
			for _, name := range level {
				if stem != name {
					continue
				}
				if found && owner.FileID != c.FileID {
					return candidate{}, false
				}
				if !found {
					owner, found = c, true
				}
			}
		}
		if found {
			return candidate{
				entry:      owner,
				confidence: model.ConfidenceMedium,
				reason: fmt.Sprintf("%s, written beside %s, %d level(s) up the inheritance chain of %s",
					ruleExtension, strings.TrimSuffix(path.Base(owner.FilePath), path.Ext(owner.FilePath)), depth, d.receiver),
			}, true
		}
		var next []string
		for _, t := range level {
			for _, p := range known[t] {
				if p == "" {
					continue
				}
				if _, dup := seen[p]; dup {
					continue
				}
				seen[p] = struct{}{}
				next = append(next, p)
			}
		}
		level = next
	}
	return candidate{}, false
}
