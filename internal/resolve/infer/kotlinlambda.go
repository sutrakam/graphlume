package infer

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # A bare call in a lambda that has a receiver
//
//	fun scale() {}
//	fun f(s: Shape) { with(s) { scale() } }
//
// Inside `with(s) { ... }`, `s.apply { ... }` and `s.run { ... }`, `this` is s, and
// a member of s is nearer than anything the function around the lambda sees:
// where Shape declares scale, that is the one called, and the top-level scale
// is not. The parser says what the lambda is run on (parse/lang_kotlin_lambda.go).
//
//   - The type is stated: its member, or an extension declared on it, is the
//     answer. A type that has neither leaves the call to the ordinary rules.
//   - It is not, and some other type declares a member of the name: that type
//     may be what `this` is, so what the ordinary rules bind is medium.
//   - The lambda is passed to a function that may or may not run it on
//     something (`launch { ... }`): the same for a top-level function. A member of
//     the class around the lambda stays as it is.

// ruleLambdaReceiver is the reason an edge to a member of the value a lambda is
// run on carries.
const ruleLambdaReceiver = "declared on the value the lambda is run on"

// ruleLambdaMayReach is appended to a binding a lambda's receiver may take.
const ruleLambdaMayReach = "; the lambda it is written in may be run on a value that declares one"

func (r *Resolver) callBareInLambda(c call, stats *Stats) decision {
	on := c.ref.Receiver
	c.ref.Receiver = ""
	if on != model.LambdaReceiver && on != model.LambdaUnknown {
		c.named(on)
		if t, found, _ := r.typeNamed(c, on); found && !c.memberArityRulesOut(t) {
			if d, ok := c.bindMember(t, ruleLambdaReceiver); ok && d.verdict == verdictBound {
				return d
			}
		}
	}

	n := len(r.deferred)
	d := r.callBare(c, stats)
	if !c.declaredOnAnother() {
		return d
	}
	unsure := func(best candidate) candidate {
		_, member := memberOwner(best.entry)
		if best.entry.ID == 0 || on == model.LambdaUnknown && member || !best.confidence.AtLeast(model.ConfidenceHigh) {
			return best
		}
		best.confidence = model.ConfidenceMedium
		best.reason += ruleLambdaMayReach
		return best
	}
	switch {
	case d.verdict == verdictBound:
		d.best = unsure(d.best)
	case d.verdict == verdictDeferred && len(r.deferred) == n+1 && r.deferred[n].hasFallback:
		settled := r.deferred[n].fallback
		if r.deferred[n].settledFallback != nil {
			settled = *r.deferred[n].settledFallback
		}
		settled = unsure(settled)
		r.deferred[n].settledFallback = &settled
	}
	return d
}

// declaredOnAnother reports whether a type the call is not written in declares
// a member of the call's name.
func (c call) declaredOnAnother() bool {
	inside := func(s registry.SymbolIndexEntry) bool {
		owner := ownerQual(s)
		return s.FileID == c.fr.FileID && (c.class == owner || strings.HasPrefix(c.class, owner+"."))
	}
	for _, s := range c.cands {
		if _, member := memberOwner(s); member && isCallableKind(s.Kind) && s.Extends == "" && !inside(s) {
			return true
		}
	}
	return false
}
