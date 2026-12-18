package parse

import (
	ts "github.com/odvcencio/gotreesitter"
)

// Moose, Moo, Mouse and Mojo::Base declare an attribute with `has`, which makes
// an accessor method of the attribute's name:
//
//	has name => 'x';              has 'age';
//	has [qw(a b)] => sub { 1 };   has(size => (is => 'ro'));
//
// Each name is a method of the package it is written in (perlOwners), so that
// `$self->name` reaches it. `has '+name'` changes an attribute a parent
// declared and declares nothing.
func init() {
	treeTagAdders["perl"] = perlHasAccessors
}

func perlHasAccessors(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	stack := []*ts.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		if n.Type(lang) == "expression_statement" {
			for _, w := range perlHasNames(n, lang, src) {
				tags = append(tags, ts.Tag{Kind: "definition.method", Name: w.text, Range: n.Range(), NameRange: w.at})
			}
			continue
		}
		for _, kid := range n.Children() {
			if kid != nil && kid.IsNamed() {
				stack = append(stack, kid)
			}
		}
	}
	return tags
}

// perlHasNames are the attribute names a `has` statement declares, or none for
// any other statement.
func perlHasNames(st *ts.Node, lang *ts.Language, src []byte) []perlWord {
	call := st.NamedChild(0)
	if call == nil {
		return nil
	}
	switch call.Type(lang) {
	case "ambiguous_function_call_expression", "function_call_expression":
	default:
		return nil
	}
	fn := call.ChildByFieldName("function", lang)
	if fn == nil || fn.Text(src) != "has" || call.NamedChildCount() < 2 {
		return nil
	}
	first := call.NamedChild(1)
	if first.Type(lang) == "list_expression" || first.Type(lang) == "parenthesized_expression" {
		if first.NamedChildCount() == 0 {
			return nil
		}
		first = first.NamedChild(0)
	}
	var out []perlWord
	var collect func(n *ts.Node)
	collect = func(n *ts.Node) {
		switch n.Type(lang) {
		case "string_content", "autoquoted_bareword":
			out = append(out, perlWordsIn(n, src, perlIdentifier)...)
			return
		case "string_literal", "interpolated_string_literal", "quoted_word_list", "anonymous_array_expression", "list_expression":
			for _, kid := range n.Children() {
				if kid != nil && kid.IsNamed() {
					collect(kid)
				}
			}
		}
	}
	collect(first)
	return out
}

// perlIdentifier reports whether a word is a Perl identifier, any case.
func perlIdentifier(w string) bool {
	for i := 0; i < len(w); i++ {
		c := w[i]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return w != ""
}
