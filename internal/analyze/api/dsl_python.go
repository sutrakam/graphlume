package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/parse"
)

func (c *dslConv) pyBody(n *parse.SyntaxNode) []*dslNode {
	var out []*dslNode
	for _, ch := range n.NamedChildren() {
		if v := c.py(ch); v != nil {
			out = append(out, v)
		}
	}
	return out
}

func (c *dslConv) py(n *parse.SyntaxNode) *dslNode {
	if n == nil {
		return nil
	}
	at := func(k dslKind, s string) *dslNode { return &dslNode{Kind: k, S: s, Line: n.Line, End: n.EndLine} }
	switch n.Type {
	case "expression_statement", "parenthesized_expression":
		if kids := n.NamedChildren(); len(kids) == 1 {
			return c.py(kids[0])
		}
	case "call":
		out := at(dslCall, "")
		fn := n.Child("function")
		if fn != nil && fn.Type == "attribute" {
			out.Recv, out.S = c.py(fn.Child("object")), c.text(fn.Child("attribute"))
		} else if fn != nil && fn.Type == "identifier" {
			out.S = c.text(fn)
		} else {
			out.Recv = c.py(fn)
		}
		if args := n.Child("arguments"); args != nil {
			for _, a := range args.NamedChildren() {
				if a.Type == "keyword_argument" {
					nm := a.Child("name")
					out.Keys = append(out.Keys, dslPair{
						Key: &dslNode{Kind: dslName, S: c.text(nm), Line: a.Line, End: a.EndLine},
						Val: c.py(a.Child("value")),
					})
					continue
				}
				out.Args = append(out.Args, c.py(a))
			}
		}
		return out
	case "identifier", "attribute", "dotted_name", "true", "false", "none", "integer":
		return at(dslName, c.text(n))
	case "string", "concatenated_string":
		out := at(dslStr, "")
		var b strings.Builder
		var read func(s *parse.SyntaxNode)
		read = func(s *parse.SyntaxNode) {
			for _, ch := range s.Children {
				switch ch.Type {
				case "string_content":
					// Escapes are children of the content; its text holds them.
					b.WriteString(c.text(ch))
				case "interpolation":
					out.Dyn = true
				case "string":
					read(ch)
				}
			}
		}
		read(n)
		out.S = b.String()
		return out
	case "list", "tuple", "set":
		out := at(dslList, "")
		for _, ch := range n.NamedChildren() {
			out.Args = append(out.Args, c.py(ch))
		}
		return out
	case "dictionary":
		out := at(dslMap, "")
		for _, ch := range n.NamedChildren() {
			if ch.Type == "pair" {
				out.Keys = append(out.Keys, dslPair{Key: c.py(ch.Child("key")), Val: c.py(ch.Child("value"))})
			}
		}
		return out
	case "lambda":
		out := at(dslFunc, "")
		if v := c.py(n.Child("body")); v != nil {
			out.Body = []*dslNode{v}
		}
		return out
	case "assignment":
		out := at(dslAssign, c.text(n.Child("left")))
		if r := n.Child("right"); r != nil {
			out.Args = []*dslNode{c.py(r)}
		}
		return out
	case "decorated_definition":
		def := c.py(n.Child("definition"))
		if def == nil {
			return nil
		}
		for _, d := range n.Children {
			if d.Type != "decorator" {
				continue
			}
			if kids := d.NamedChildren(); len(kids) == 1 {
				def.Decor = append(def.Decor, c.py(kids[0]))
			}
		}
		return def
	case "function_definition", "class_definition":
		out := at(dslDef, c.text(n.Child("name")))
		out.Tag = "function"
		if n.Type == "class_definition" {
			out.Tag = "class"
			if sup := n.Child("superclasses"); sup != nil {
				for _, ch := range sup.NamedChildren() {
					if ch.Type != "keyword_argument" {
						out.Args = append(out.Args, c.py(ch))
					}
				}
			}
		}
		if b := n.Child("body"); b != nil {
			out.Body = c.pyBody(b)
		}
		return out
	case "import_statement", "import_from_statement":
		out := at(dslOther, c.text(n))
		out.Tag = "import"
		return out
	case "comment":
		return nil
	}
	return c.nested(n, c.py)
}
