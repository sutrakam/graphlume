package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/parse"
)

// rubyBody converts the statements of a program, a block or a class body.
func (c *dslConv) rubyBody(n *parse.SyntaxNode) []*dslNode {
	var out []*dslNode
	for _, ch := range n.NamedChildren() {
		if v := c.ruby(ch); v != nil {
			out = append(out, v)
		}
	}
	return out
}

func (c *dslConv) ruby(n *parse.SyntaxNode) *dslNode {
	if n == nil {
		return nil
	}
	at := func(k dslKind, s string) *dslNode { return &dslNode{Kind: k, S: s, Line: n.Line, End: n.EndLine} }
	switch n.Type {
	case "call":
		out := at(dslCall, c.text(n.Child("method")))
		if r := n.Child("receiver"); r != nil {
			out.Recv = c.ruby(r)
		}
		if args := n.Child("arguments"); args != nil {
			c.rubyArgs(args, out)
		}
		if b := n.Child("block"); b != nil {
			out.HasBlock = true
			if body := b.Child("body"); body != nil {
				out.Body = c.rubyBody(body)
			}
		}
		return out
	case "identifier", "constant", "scope_resolution", "self", "instance_variable", "global_variable",
		"true", "false", "nil", "integer":
		return at(dslName, c.text(n))
	case "string", "bare_string":
		out := at(dslStr, "")
		var b strings.Builder
		for _, ch := range n.Children {
			switch ch.Type {
			case "string_content", "escape_sequence":
				b.WriteString(c.text(ch))
			case "interpolation":
				out.Dyn = true
			}
		}
		out.S = b.String()
		return out
	case "simple_symbol":
		return at(dslSym, strings.TrimPrefix(c.text(n), ":"))
	case "hash_key_symbol":
		return at(dslSym, c.text(n))
	case "bare_symbol", "delimited_symbol":
		out := at(dslSym, "")
		for _, ch := range n.Children {
			switch ch.Type {
			case "string_content":
				out.S += c.text(ch)
			case "interpolation":
				out.Dyn = true
			}
		}
		return out
	case "array", "symbol_array", "string_array":
		out := at(dslList, "")
		for _, ch := range n.NamedChildren() {
			out.Args = append(out.Args, c.ruby(ch))
		}
		return out
	case "hash":
		out := at(dslMap, "")
		for _, ch := range n.NamedChildren() {
			if ch.Type == "pair" {
				out.Keys = append(out.Keys, c.rubyPair(ch))
			}
		}
		return out
	case "lambda":
		out := at(dslFunc, "")
		if b := n.Child("body"); b != nil {
			if body := b.Child("body"); body != nil {
				out.Body = c.rubyBody(body)
			}
		}
		return out
	case "parenthesized_statements":
		if kids := n.NamedChildren(); len(kids) == 1 {
			return c.ruby(kids[0])
		}
	case "class", "module", "method", "singleton_method":
		out := at(dslDef, c.text(n.Child("name")))
		out.Tag = n.Type
		if n.Type == "singleton_method" {
			out.Tag = "method"
		}
		if sup := n.Child("superclass"); sup != nil {
			for _, ch := range sup.NamedChildren() {
				out.Args = append(out.Args, c.ruby(ch))
			}
		}
		if b := n.Child("body"); b != nil {
			out.Body = c.rubyBody(b)
		}
		return out
	case "comment":
		return nil
	}
	// Anything else (if, unless, case, class, module, begin, assignment) is
	// transparent: the statements inside it are still read.
	return c.nested(n, c.ruby)
}

func (c *dslConv) rubyPair(n *parse.SyntaxNode) dslPair {
	return dslPair{Key: c.ruby(n.Child("key")), Val: c.ruby(n.Child("value"))}
}

func (c *dslConv) rubyArgs(args *parse.SyntaxNode, out *dslNode) {
	for _, ch := range args.NamedChildren() {
		switch ch.Type {
		case "pair":
			out.Keys = append(out.Keys, c.rubyPair(ch))
		case "hash":
			// `get('/a', { to: 'x#y' })`: an explicit options hash.
			for _, p := range ch.NamedChildren() {
				if p.Type == "pair" {
					out.Keys = append(out.Keys, c.rubyPair(p))
				}
			}
		case "block_argument":
			out.HasBlock = true
		default:
			out.Args = append(out.Args, c.ruby(ch))
		}
	}
}
