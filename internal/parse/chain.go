package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// # Calls on the value of another call: `newReq().set(1).done()`
//
// A fluent API is a chain of calls, each made on what the one before returns.
// The receiver of `set` is the call `newReq()`, and the receiver of `done` is
// the call `set(1)`; as text, each is an expression with no name, and the
// resolver would have only the method's name to go by, which two builders that
// both declare `set` and `done` leave undecided.
//
// The link is recorded as a variable initialised from a call is (producerOf):
// the call's shape names, in from, the start of the name of the call it is made
// on, and the reference carries that call's position as its value. The resolver
// then types the call by what the earlier call declares it returns
// (internal/resolve/infer/returned.go), link by link: the first link is bound
// as any call is, each following one to a member of the type the one before
// returns, and the edge is never more confident than the weakest link.
//
// POSITIONS. Every call of a chain starts where the chain does, so a chained
// call is recorded at its own name instead (generic.go): that gives each link a
// position of its own for the next to name, and puts the links in the order
// they are made, which is the order the resolver binds a file's references in.
//
// WHICH CALLS. A receiver that is exactly one call the tags query reported:
// its expression starts where this call's does and ends where this call's
// receiver text ends, and no other call shares that range. `(a ? b : c).f()`, `x[0].f()` and a cast are left an expression.
// Rust's `f()?.g()` is left too: `?` reaches the type argument of the Result
// f returns, which the return type is read without.

// chainLanguages are the languages in which a call on the value of another
// call is linked to it: those whose declared return types are read
// (returns.go), less Python, whose calls pyscope.go types.
var chainLanguages = map[string]bool{
	"go": true, "java": true, "c_sharp": true, "typescript": true, "tsx": true,
	"php": true, "kotlin": true, "rust": true, "scala": true, "swift": true, "dart": true,
}

// chainOperators are the member operators a link of a chain is written with,
// longest first so that `?->` is not read as `->`.
var chainOperators = []string{"?->", "->", "?.", "!.", "."}

// indexCallRanges maps the byte range of each call expression to the start of
// the name it calls. A range two calls share maps to 0: the chain is found by
// the range, and the link must name one call.
func (w *shWalker) indexCallRanges(tags []ts.Tag, facts *shapeFacts) {
	if !chainLanguages[w.language] {
		return
	}
	w.callByRange = make(map[[2]uint32]uint32, len(tags))
	for _, tag := range tags {
		if !isCallTag(tag.Kind) || facts.calls[tag.NameRange.StartByte].notCall {
			continue
		}
		key := [2]uint32{tag.Range.StartByte, tag.Range.EndByte}
		if _, dup := w.callByRange[key]; dup {
			w.callByRange[key] = 0
			continue
		}
		w.callByRange[key] = tag.NameRange.StartByte
	}
}

// chainOf returns the start of the name of the call a call is made on, or 0
// when its receiver is not exactly one call. See the comment at the top.
func (w *shWalker) chainOf(tag ts.Tag) uint32 {
	start, nameStart := tag.Range.StartByte, tag.NameRange.StartByte
	if w.callByRange == nil || nameStart <= start || int(nameStart) > len(w.src) {
		return 0
	}
	pre := strings.TrimRight(string(w.src[start:nameStart]), " \t\r\n")
	cut := false
	for _, op := range chainOperators {
		if strings.HasSuffix(pre, op) {
			pre, cut = pre[:len(pre)-len(op)], true
			break
		}
	}
	if !cut {
		return 0
	}
	pre = strings.TrimRight(pre, " \t\r\n")
	if w.language == "kotlin" {
		// `f()!!.g()`: the not-null assertion keeps the type f returns.
		pre = strings.TrimSuffix(pre, "!!")
	}
	if !strings.HasSuffix(pre, ")") {
		return 0
	}
	return w.callByRange[[2]uint32{start, start + uint32(len(pre))}] //nolint:gosec // G115: pre is a slice of a source under the parse size limit, far below 4 GiB
}
