package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/parse"
)

func (c *dslConv) phpBody(n *parse.SyntaxNode) []*dslNode {
	var out []*dslNode
	doc := ""
	for _, ch := range n.Children {
		if ch.Type == "comment" {
			doc = c.text(ch)
			continue
		}
		if !ch.Named {
			continue
		}
		if v := c.php(ch); v != nil {
			if v.Kind == dslDef {
				v.Doc = doc
			}
			out = append(out, v)
		}
		doc = ""
	}
	return out
}

func (c *dslConv) php(n *parse.SyntaxNode) *dslNode {
	if n == nil {
		return nil
	}
	at := func(k dslKind, s string) *dslNode { return &dslNode{Kind: k, S: s, Line: n.Line, End: n.EndLine} }
	switch n.Type {
	case "expression_statement", "parenthesized_expression", "argument":
		if kids := n.NamedChildren(); len(kids) == 1 {
			return c.php(kids[0])
		}
	case "scoped_call_expression", "member_call_expression", "nullsafe_member_call_expression", "function_call_expression":
		out := at(dslCall, "")
		switch n.Type {
		case "scoped_call_expression":
			out.Recv, out.S = c.php(n.Child("scope")), c.text(n.Child("name"))
		case "function_call_expression":
			out.S = c.text(n.Child("function"))
		default:
			out.Recv, out.S = c.php(n.Child("object")), c.text(n.Child("name"))
		}
		c.phpArgs(n.Child("arguments"), out)
		return out
	case "string", "encapsed_string", "heredoc", "nowdoc":
		out := at(dslStr, "")
		var b strings.Builder
		for _, ch := range n.Children {
			switch {
			case ch.Type == "string_content" || ch.Type == "escape_sequence" || ch.Type == "string_value":
				b.WriteString(c.text(ch))
			case ch.Named:
				out.Dyn = true
			}
		}
		out.S = b.String()
		return out
	case "name", "qualified_name", "variable_name", "relative_scope", "namespace_name", "boolean", "null", "integer":
		return at(dslName, c.text(n))
	case "class_constant_access_expression":
		kids := n.NamedChildren()
		if len(kids) == 2 && c.text(kids[1]) == "class" {
			return at(dslName, c.text(kids[0]))
		}
		return at(dslName, c.text(n))
	case "array_creation_expression":
		out := at(dslList, "")
		for _, el := range n.NamedChildren() {
			if el.Type != "array_element_initializer" {
				continue
			}
			kids := el.NamedChildren()
			switch len(kids) {
			case 1:
				out.Args = append(out.Args, c.php(kids[0]))
			case 2:
				out.Kind = dslMap
				out.Keys = append(out.Keys, dslPair{Key: c.php(kids[0]), Val: c.php(kids[1])})
			}
		}
		return out
	case "anonymous_function", "arrow_function", "anonymous_function_creation_expression":
		out := at(dslFunc, "")
		if b := n.Child("body"); b != nil {
			if b.Type == "compound_statement" {
				out.Body = c.phpBody(b)
			} else if v := c.php(b); v != nil {
				out.Body = []*dslNode{v}
			}
		}
		return out
	case "class_declaration", "method_declaration", "function_definition":
		out := at(dslDef, c.text(n.Child("name")))
		out.Tag = map[string]string{"class_declaration": "class", "method_declaration": "method", "function_definition": "function"}[n.Type]
		if attrs := n.Child("attributes"); attrs != nil {
			for _, g := range attrs.NamedChildren() {
				for _, a := range g.NamedChildren() {
					if a.Type != "attribute" {
						continue
					}
					d := &dslNode{Kind: dslCall, Line: a.Line, End: a.EndLine}
					if nm := a.FirstOfType("name", "qualified_name"); nm != nil {
						d.S = c.text(nm)
					}
					c.phpArgs(a.Child("parameters"), d)
					out.Decor = append(out.Decor, d)
				}
			}
		}
		if b := n.Child("body"); b != nil {
			out.Body = c.phpBody(b)
		}
		// The definition's own line is its name's, not its first attribute's.
		if nm := n.Child("name"); nm != nil {
			out.Line = nm.Line
		}
		return out
	case "namespace_use_declaration":
		out := at(dslOther, c.text(n))
		out.Tag = "import"
		return out
	case "namespace_definition":
		out := at(dslOther, c.text(n.Child("name")))
		out.Tag = "namespace"
		if b := n.Child("body"); b != nil {
			out.Body = c.phpBody(b)
		}
		return out
	case "compound_statement", "program", "declaration_list":
		return c.other(n, c.phpBody(n))
	case "comment", "php_tag", "text", "text_interpolation":
		return nil
	}
	return c.nested(n, c.php)
}

func (c *dslConv) phpArgs(args *parse.SyntaxNode, out *dslNode) {
	if args == nil {
		return
	}
	for _, a := range args.NamedChildren() {
		if a.Type != "argument" {
			continue
		}
		if nm := a.Child("name"); nm != nil {
			var val *dslNode
			for _, k := range a.NamedChildren() {
				if k != nm {
					val = c.php(k)
				}
			}
			out.Keys = append(out.Keys, dslPair{Key: &dslNode{Kind: dslName, S: c.text(nm), Line: nm.Line, End: nm.EndLine}, Val: val})
			continue
		}
		if kids := a.NamedChildren(); len(kids) == 1 {
			out.Args = append(out.Args, c.php(kids[0]))
		}
	}
}
