package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # A using-declaration in a block qualifies the bare calls after it
//
//	void custom_flags_example() {
//	    using logkit::details::make_unique;  // for pre c++14
//	    auto formatter = make_unique<logkit::pattern_formatter>();
//
// `using a::b::f;` in a block introduces f, the f of namespace (or class)
// a::b, into that block; block scope is searched before the class and the
// namespaces around it, so a bare `f(...)` written after the declaration and
// before the block closes names that f. The call is recorded as if it were
// written `a::b::f(...)`, a scoped call the resolver binds through the
// namespace (cppns.go) or, for `std::swap`, recognises as the library's.
//
// Only a block: a using-declaration at namespace scope is hidden inside a
// member function by a member of the same name, which the text alone cannot
// rule out. `using namespace ns;` and an alias declaration (`using T = U;`)
// introduce no single name and are not read.
func (w *shWalker) qualifyUsingDeclared(root *ts.Node, tags []ts.Tag, facts *shapeFacts) {
	type using struct {
		name, qual string
		from, to   uint32
	}
	var decls []using
	var walk func(n *ts.Node, depth int)
	walk = func(n *ts.Node, depth int) {
		if n == nil || depth > 200 {
			return
		}
		if n.Type(w.lang) == "using_declaration" {
			if block := n.Parent(); block != nil && block.Type(w.lang) == "compound_statement" {
				if name, qual, ok := usingDeclaredName(n, w.lang, w.src); ok {
					decls = append(decls, using{name, qual, n.EndByte(), block.EndByte()})
				}
			}
			return
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i), depth+1)
		}
	}
	walk(root, 0)
	if len(decls) == 0 {
		return
	}
	for _, tag := range tags {
		if !isCallTag(tag.Kind) {
			continue
		}
		at := tag.NameRange.StartByte
		sh, ok := facts.calls[at]
		if !ok || sh.kind != model.ReceiverBare || sh.notCall || sh.indirect {
			continue
		}
		for _, d := range decls {
			if d.name == tag.Name && at >= d.from && at < d.to {
				facts.calls[at] = callShape{kind: model.ReceiverScope, receiver: d.qual}
				break
			}
		}
	}
}

// usingDeclaredName reads `using a::b::f;` as f and a::b. A declaration with
// the namespace keyword, or with no qualifier, yields nothing.
func usingDeclaredName(n *ts.Node, lang *ts.Language, src []byte) (name, qual string, ok bool) {
	for i := 0; i < n.ChildCount(); i++ {
		if c := n.Child(i); c != nil && c.Type(lang) == "namespace" {
			return "", "", false
		}
	}
	var id *ts.Node
	for i := 0; i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c != nil && c.Type(lang) == "qualified_identifier" {
			id = c
			break
		}
	}
	if id == nil {
		return "", "", false
	}
	text := strings.Join(strings.Fields(id.Text(src)), "")
	text = strings.TrimPrefix(text, "::")
	i := strings.LastIndex(text, "::")
	if i <= 0 {
		return "", "", false
	}
	name, qual = text[i+2:], text[:i]
	if name == "" || strings.ContainsAny(name, "<>~") || strings.ContainsAny(qual, "<>") {
		return "", "", false
	}
	return name, qual, true
}
