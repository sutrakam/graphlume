package parse

import (
	"sort"

	ts "github.com/odvcencio/gotreesitter"
)

// # Calls with no receiver, no arguments and no parentheses
//
// In Ruby `timestamp`, `options` and `package_name` written alone are calls
// of a method of the same name on self: the grammar reads them as plain
// identifiers, the same node a local variable is, so the call query (which
// wants a `call` node) never saw them. A test calling its helper
// (`rakefile_access`) or a class calling its own reader (`timestamp + 1`) had
// no reference, and nothing found those methods' callers.
//
// An identifier inside a method body is a call when no local of that name is
// declared in the method: not a parameter, not assigned anywhere in it, not a
// block parameter, not a rescue variable, not a loop variable. A name declared
// anywhere in the method is a local throughout it. That drops a use before its
// first assignment, which would be a call, and keeps every use after it from
// being taken for one. The reference is recorded as a call on no receiver, and
// the resolver binds it, as it binds any receiverless call, to a method of the
// enclosing class, its ancestors and what it includes, or to nothing.
//
// Only method bodies are read. A class body's statements and the blocks passed
// to a DSL at the top of a file are not, because there a bare identifier is as
// often a local of the block as a call, and no declaration list is kept.

// rubyBareKind marks the tags this pass adds, so the receiver is recorded as
// none instead of read from a call node the tag does not have.
const rubyBareKind = "reference.call.bare"

func init() {
	treeTagAdders["ruby"] = rubyBareCalls
}

type rubyBare struct {
	lang *ts.Language
	src  []byte
	out  []ts.Tag
	seen map[uint32]bool
}

func rubyBareCalls(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	tags = dropRubyAnonymousAttributes(root, lang, src, tags)
	w := &rubyBare{lang: lang, src: src, seen: map[uint32]bool{}}
	for _, t := range tags {
		if isCallTag(t.Kind) {
			w.seen[t.NameRange.StartByte] = true
		}
	}
	w.find(root)
	if len(w.out) == 0 {
		return tags
	}
	out := append(append(make([]ts.Tag, 0, len(tags)+len(w.out)), tags...), w.out...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Range.StartByte < out[j].Range.StartByte })
	return out
}

// find visits every method, however it is nested in classes and modules.
func (w *rubyBare) find(n *ts.Node) {
	switch n.Type(w.lang) {
	case "method", "singleton_method":
		locals := map[string]bool{}
		w.declared(n, locals)
		for i := 0; i < int(n.NamedChildCount()); i++ {
			c := n.NamedChild(i)
			switch c.Type(w.lang) {
			case "method_parameters":
				continue
			}
			if c.StartByte() == n.ChildByFieldName("name", w.lang).StartByte() {
				continue
			}
			w.uses(c, locals)
		}
		return
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		w.find(n.NamedChild(i))
	}
}

// declared collects every name the method declares as a local.
func (w *rubyBare) declared(n *ts.Node, into map[string]bool) {
	switch n.Type(w.lang) {
	case "method_parameters", "block_parameters", "lambda_parameters", "exception_variable",
		"left_assignment_list", "destructured_left_assignment", "destructured_parameter":
		w.allIdentifiers(n, into)
	case "assignment", "operator_assignment":
		if l := n.ChildByFieldName("left", w.lang); l != nil {
			w.allIdentifiers(l, into)
		}
	case "for":
		if p := n.ChildByFieldName("pattern", w.lang); p != nil {
			w.allIdentifiers(p, into)
		}
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		w.declared(n.NamedChild(i), into)
	}
}

func (w *rubyBare) allIdentifiers(n *ts.Node, into map[string]bool) {
	if n.Type(w.lang) == "identifier" {
		into[n.Text(w.src)] = true
		return
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		w.allIdentifiers(n.NamedChild(i), into)
	}
}

// uses records each identifier in n that is not a declared local and is not
// the name of a call already tagged.
func (w *rubyBare) uses(n *ts.Node, locals map[string]bool) {
	switch n.Type(w.lang) {
	case "identifier":
		name := n.Text(w.src)
		if locals[name] || w.seen[n.StartByte()] {
			return
		}
		w.seen[n.StartByte()] = true
		r := n.Range()
		w.out = append(w.out, ts.Tag{Kind: rubyBareKind, Name: name, Range: r, NameRange: r})
		return
	case "call":
		// The method name of `a.b` is tagged by the call query; only the
		// receiver and the arguments can hold a bare identifier.
		m := n.ChildByFieldName("method", w.lang)
		for i := 0; i < int(n.NamedChildCount()); i++ {
			c := n.NamedChild(i)
			if m != nil && c.StartByte() == m.StartByte() && c.EndByte() == m.EndByte() {
				continue
			}
			w.uses(c, locals)
		}
		return
	case "assignment", "operator_assignment":
		// The target is a declaration, not a use.
		if l := n.ChildByFieldName("left", w.lang); l != nil && l.Type(w.lang) == "identifier" {
			if r := n.ChildByFieldName("right", w.lang); r != nil {
				w.uses(r, locals)
			}
			return
		}
	case "method_parameters", "block_parameters", "lambda_parameters":
		return
	case "method", "singleton_method":
		// A definition nested in the body (`obj.instance_eval do def x`):
		// its name is not a use, and its body has locals of its own.
		w.find(n)
		return
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		w.uses(n.NamedChild(i), locals)
	}
}

// rubyAttributeCalls are the calls that declare an attribute (lang_ruby.go).
var rubyAttributeCalls = map[string]bool{"attr_reader": true, "attr_writer": true, "attr_accessor": true}

// dropRubyAnonymousAttributes removes the attribute definitions written in a
// block that no class or module encloses: `define_class("User") do
// attr_accessor :foo end` or `Class.new do attr_reader :x end` at the top of a
// spec. The attribute belongs to a class made at run time, which has no name
// here, and recorded as a method of the file it was what a DSL call of the
// same name written beside it (`foo { 123 }`) bound to.
func dropRubyAnonymousAttributes(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	var kept []ts.Tag
	byRange := newDescIndex(root)
	for i, t := range tags {
		if t.Kind != "definition.method" || !rubyAnonymousAttribute(byRange, lang, src, t) {
			if kept != nil {
				kept = append(kept, t)
			}
			continue
		}
		if kept == nil {
			kept = append(make([]ts.Tag, 0, len(tags)), tags[:i]...)
		}
	}
	if kept == nil {
		return tags
	}
	return kept
}

func rubyAnonymousAttribute(byRange *descIndex, lang *ts.Language, src []byte, t ts.Tag) bool {
	n := byRange.named(t.Range.StartByte, t.Range.EndByte)
	if n == nil || n.Type(lang) != "call" {
		return false
	}
	m := n.ChildByFieldName("method", lang)
	if m == nil || !rubyAttributeCalls[m.Text(src)] {
		return false
	}
	inBlock := false
	for a := n.Parent(); a != nil; a = a.Parent() {
		switch a.Type(lang) {
		case "class", "module", "singleton_class", "method", "singleton_method":
			return false
		case "block", "do_block":
			inBlock = true
		}
	}
	return inBlock
}
