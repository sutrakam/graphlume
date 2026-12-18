package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/parse"
)

func (c *dslConv) exBody(n *parse.SyntaxNode) []*dslNode {
	var out []*dslNode
	for _, ch := range n.NamedChildren() {
		if v := c.ex(ch); v != nil {
			out = append(out, v)
		}
	}
	return out
}

func (c *dslConv) ex(n *parse.SyntaxNode) *dslNode {
	if n == nil {
		return nil
	}
	at := func(k dslKind, s string) *dslNode { return &dslNode{Kind: k, S: s, Line: n.Line, End: n.EndLine} }
	switch n.Type {
	case "call":
		out := at(dslCall, "")
		target := n.Child("target")
		switch {
		case target == nil:
		case target.Type == "dot":
			// `Mod.fun(args)`: the module is the receiver.
			out.Recv, out.S = c.ex(target.Child("left")), c.text(target.Child("right"))
		default:
			out.S = c.text(target)
		}
		for _, ch := range n.NamedChildren() {
			switch ch.Type {
			case "arguments":
				for _, a := range ch.NamedChildren() {
					if a.Type == "keywords" {
						out.Keys = append(out.Keys, c.exPairs(a)...)
						continue
					}
					out.Args = append(out.Args, c.ex(a))
				}
			case "do_block":
				out.HasBlock = true
				out.Body = c.exBody(ch)
			}
		}
		return out
	case "alias", "identifier", "boolean", "nil", "integer":
		return at(dslName, c.text(n))
	case "atom":
		return at(dslSym, strings.TrimPrefix(c.text(n), ":"))
	case "quoted_atom":
		out := at(dslSym, "")
		for _, ch := range n.Children {
			if ch.Type == "quoted_content" {
				out.S += c.text(ch)
			} else if ch.Type == "interpolation" {
				out.Dyn = true
			}
		}
		return out
	case "string", "charlist":
		out := at(dslStr, "")
		for _, ch := range n.Children {
			switch ch.Type {
			case "quoted_content", "escape_sequence":
				out.S += c.text(ch)
			case "interpolation":
				out.Dyn = true
			}
		}
		return out
	case "list", "tuple":
		out := at(dslList, "")
		for _, ch := range n.NamedChildren() {
			if ch.Type == "keywords" {
				out.Kind = dslMap
				out.Keys = append(out.Keys, c.exPairs(ch)...)
				continue
			}
			out.Args = append(out.Args, c.ex(ch))
		}
		return out
	case "keywords":
		out := at(dslMap, "")
		out.Keys = c.exPairs(n)
		return out
	case "comment":
		return nil
	}
	return c.nested(n, c.ex)
}

func (c *dslConv) exPairs(n *parse.SyntaxNode) []dslPair {
	var out []dslPair
	for _, p := range n.NamedChildren() {
		if p.Type != "pair" {
			continue
		}
		k := p.Child("key")
		name := strings.TrimSuffix(strings.TrimSpace(c.text(k)), ":")
		name = dslUnquote(name)
		out = append(out, dslPair{
			Key: &dslNode{Kind: dslSym, S: name, Line: p.Line, End: p.EndLine},
			Val: c.ex(p.Child("value")),
		})
	}
	return out
}
