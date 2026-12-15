package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// # A Rust value whose type is a generic parameter has the type of its bound
//
// `fn run<A: Automaton + ?Sized>(aut: &A) { aut.is_special(id) }` states the
// type of `aut` as `A`, a name no definition carries, so the call bound to
// nothing. What the source does state is that `A` is an `Automaton`, and a call
// on a value of a bounded type parameter can only reach what the bound
// declares (or an inherent method of a type the bound does not name, which the
// language does not allow). The variable is therefore given the bound's trait,
// exactly as `aut: &dyn Automaton` already is, and the resolver reaches the
// trait's method and its implementations the way it does for `dyn`.
//
// Only a bound that names a trait is read. `?Sized`, a lifetime and the std
// marker traits that name no repository method are skipped, so `A: Clone +
// Automaton` is an Automaton. A parameter with no such bound stays a name.
// The bound is read from the parameter list (`<A: T>`) and from a where clause
// (`where A: T`) of the function or of the impl or trait around it.

// rustGenericScopes are the nodes whose type parameters a parameter or a local
// of the body can name.
var rustGenericScopes = map[string]bool{
	"function_item": true, "function_signature_item": true,
	"impl_item": true, "trait_item": true,
}

// rustMarkerTraits are bounds that say nothing about which methods a call can
// reach: none of them declares a method a repository defines.
var rustMarkerTraits = map[string]bool{
	"Sized": true, "Copy": true, "Clone": true, "Send": true, "Sync": true, "Unpin": true,
	"Debug": true, "Display": true, "Default": true, "PartialEq": true, "Eq": true,
	"PartialOrd": true, "Ord": true, "Hash": true, "Fn": true, "FnMut": true, "FnOnce": true,
}

// rustBoundOf returns the trait a type parameter named name is bounded by, as
// seen from node n, or "" when name is not a type parameter or has no usable
// bound.
func (w *shWalker) rustBoundOf(n *ts.Node, name string) string {
	if w.language != "rust" || name == "" || strings.ContainsAny(name, ":<>") {
		return ""
	}
	for p, depth := n.Parent(), 0; p != nil && depth < 64; p, depth = p.Parent(), depth+1 {
		if !rustGenericScopes[p.Type(w.lang)] {
			continue
		}
		if bound := w.rustBoundIn(p, name); bound != "" {
			return bound
		}
	}
	return ""
}

func (w *shWalker) rustBoundIn(scope *ts.Node, name string) string {
	if params := scope.ChildByFieldName("type_parameters", w.lang); params != nil {
		for i := 0; i < params.NamedChildCount(); i++ {
			c := params.NamedChild(i)
			if c == nil || c.Type(w.lang) != "type_parameter" {
				continue
			}
			if id := c.ChildByFieldName("name", w.lang); id == nil || w.text(id) != name {
				continue
			}
			if b := w.rustTraitOf(c.ChildByFieldName("bounds", w.lang)); b != "" {
				return b
			}
		}
	}
	for i := 0; i < scope.NamedChildCount(); i++ {
		where := scope.NamedChild(i)
		if where == nil || where.Type(w.lang) != "where_clause" {
			continue
		}
		for j := 0; j < where.NamedChildCount(); j++ {
			pred := where.NamedChild(j)
			if pred == nil || pred.Type(w.lang) != "where_predicate" {
				continue
			}
			left := pred.ChildByFieldName("left", w.lang)
			if left == nil || w.text(left) != name {
				continue
			}
			if b := w.rustTraitOf(pred.ChildByFieldName("bounds", w.lang)); b != "" {
				return b
			}
		}
	}
	return ""
}

// rustTraitOf returns the first bound that names a trait worth following.
func (w *shWalker) rustTraitOf(bounds *ts.Node) string {
	if bounds == nil {
		return ""
	}
	for i := 0; i < bounds.NamedChildCount(); i++ {
		c := bounds.NamedChild(i)
		if c == nil {
			continue
		}
		switch c.Type(w.lang) {
		case "type_identifier", "scoped_type_identifier", "generic_type":
		default:
			continue
		}
		name := normalizeType(w.text(c))
		if j := strings.LastIndexAny(name, ".:"); j >= 0 {
			name = name[j+1:]
		}
		if name != "" && !rustMarkerTraits[name] {
			return name
		}
	}
	return ""
}

// rustGenericsOf returns the bound trait of each type parameter n declares, in
// the parameter list and in its where clause, or nil when n is not a Rust
// function, impl or trait or declares none.
func (w *shWalker) rustGenericsOf(n *ts.Node) map[string]string {
	if w.language != "rust" || !rustGenericScopes[n.Type(w.lang)] {
		return nil
	}
	var out map[string]string
	add := func(name string, bounds *ts.Node) {
		if name == "" || bounds == nil {
			return
		}
		if b := w.rustTraitOf(bounds); b != "" {
			if out == nil {
				out = make(map[string]string, 2)
			}
			if _, seen := out[name]; !seen {
				out[name] = b
			}
		}
	}
	if params := n.ChildByFieldName("type_parameters", w.lang); params != nil {
		for i := 0; i < params.NamedChildCount(); i++ {
			c := params.NamedChild(i)
			if c == nil || c.Type(w.lang) != "type_parameter" {
				continue
			}
			if id := c.ChildByFieldName("name", w.lang); id != nil {
				add(w.text(id), c.ChildByFieldName("bounds", w.lang))
			}
		}
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		where := n.NamedChild(i)
		if where == nil || where.Type(w.lang) != "where_clause" {
			continue
		}
		for j := 0; j < where.NamedChildCount(); j++ {
			pred := where.NamedChild(j)
			if pred == nil || pred.Type(w.lang) != "where_predicate" {
				continue
			}
			if left := pred.ChildByFieldName("left", w.lang); left != nil && left.Type(w.lang) == "type_identifier" {
				add(w.text(left), pred.ChildByFieldName("bounds", w.lang))
			}
		}
	}
	return out
}

// genericBound returns the trait that bounds the type parameter named name in
// the scope the walk is in, or "" when name is not a bounded parameter there.
func (w *shWalker) genericBound(scope int, name string) string {
	if (w.language != "rust" && w.language != "kotlin") || name == "" {
		return ""
	}
	for i := scope; i >= 0 && i < len(w.scopes); i = w.scopes[i].parent {
		if b, ok := w.scopes[i].generics[name]; ok {
			return b
		}
	}
	return ""
}
