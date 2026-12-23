package parse

import (
	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// # A Rust call on the result of another call
//
// `Builder::new().build()` and `ac.builder().prefilter(true).build(&pats)` are
// calls on values no variable names, so the receiver is an expression and the
// call binds by its name alone. What the source does state is which call the
// receiver came from, and the definition of that call states what it returns:
// the same two facts a variable assigned from a call carries (returns.go), one
// hop at a time. A chain of three is three links, each resting on the one
// before it, and each is never more confident than the weaker of its two ends.
//
// Only a receiver that is exactly one call, optionally under `?`, a pair of
// parentheses or `.await`, is linked. A receiver that is a field, an index, an
// operator or a macro stays an expression. The resolver reads the link only
// when the producing call was bound to a definition that declares a return
// type, and falls back to what it did before otherwise.

// rustChainProducer returns the start byte of the name of the call whose result
// is the receiver of the call tag, or 0 when the receiver is not exactly one
// call the tags query reported.
func (w *shWalker) rustChainProducer(byRange *descIndex, tag ts.Tag) uint32 {
	call := byRange.named(tag.Range.StartByte, tag.Range.EndByte)
	if call == nil || call.Type(w.lang) != "call_expression" ||
		call.StartByte() != tag.Range.StartByte || call.EndByte() != tag.Range.EndByte {
		return 0
	}
	fn := call.ChildByFieldName("function", w.lang)
	if fn == nil || fn.Type(w.lang) != "field_expression" {
		return 0
	}
	v := fn.ChildByFieldName("value", w.lang)
	for i := 0; v != nil && i < 4; i++ {
		switch v.Type(w.lang) {
		case "try_expression", "parenthesized_expression", "await_expression":
			var inner *ts.Node
			for j := 0; j < v.NamedChildCount(); j++ {
				if inner != nil {
					return 0
				}
				inner = v.NamedChild(j)
			}
			v = inner
			continue
		}
		break
	}
	if v == nil || v.Type(w.lang) != "call_expression" {
		return 0
	}
	return w.callByRange[[2]uint32{v.StartByte(), v.EndByte()}]
}

// linkRustChains gives every call on an expression receiver the call that
// receiver came from.
func (w *shWalker) linkRustChains(root *ts.Node, tags []ts.Tag, facts *shapeFacts) {
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if !isCallTag(tag.Kind) {
			continue
		}
		at := tag.NameRange.StartByte
		sh, ok := facts.calls[at]
		if !ok || sh.kind != model.ReceiverExpr || sh.from != 0 || sh.notCall {
			continue
		}
		if from := w.rustChainProducer(byRange, tag); from != 0 && from != at {
			sh.from = from
			facts.calls[at] = sh
			facts.producers = true
		}
	}
}
