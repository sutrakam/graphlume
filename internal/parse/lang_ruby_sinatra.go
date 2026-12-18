package parse

import (
	"bytes"
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// # Sinatra route blocks are the handlers
//
// `get '/activity' do ... end` has no method behind it: the block is what
// serves the route. With no symbol for the block, the route was a dead end
// (no callees, nothing above the helpers it calls), and the calls inside it
// belonged to the top of the file.
//
// Each route block gets a function symbol, named by the route as the file
// writes it: the verb in capitals, then the enclosing `namespace` paths and
// the route's own path joined as written, then " block"
// (`GET /activity block`). Its range is the whole route call, so the calls and
// table accesses inside the block are the handler's. A bare identifier in the
// block (`@authors = get_authors`) is read as a call under the same rule as in
// a method body (lang_ruby_bare.go): a name the block does not declare.
//
// Only a file that names Sinatra is read, only a receiverless verb call whose
// first argument is a plain string literal and that opens a block, and never
// one inside a method: a Rack::Test call in a spec (`get '/users/1'`) opens no
// block.

// SinatraHandlerSuffix ends the name of a Sinatra route block's symbol.
const SinatraHandlerSuffix = " block"

// SinatraHandlerName names the symbol of a route block: verb is the DSL verb
// as written (`get`), parts the namespace paths and the route path as written.
func SinatraHandlerName(verb string, parts ...string) string {
	return strings.ToUpper(verb) + " " + strings.Join(parts, "") + SinatraHandlerSuffix
}

var sinatraVerbs = map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true}

func (w *rubyBare) sinatraRoutes(root *ts.Node) {
	if !bytes.Contains(w.src, []byte("sinatra")) && !bytes.Contains(w.src, []byte("Sinatra")) {
		return
	}
	w.sinatraIn(root, "", 0)
}

func (w *rubyBare) sinatraIn(n *ts.Node, prefix string, depth int) {
	if n == nil || depth > 64 {
		return
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Type(w.lang) {
		case "method", "singleton_method":
			continue
		case "class", "module":
			w.sinatraIn(c.ChildByFieldName("body", w.lang), "", depth+1)
			continue
		case "call":
		default:
			w.sinatraIn(c, prefix, depth+1)
			continue
		}
		m := c.ChildByFieldName("method", w.lang)
		block := c.ChildByFieldName("block", w.lang)
		if m == nil || block == nil || c.ChildByFieldName("receiver", w.lang) != nil {
			continue
		}
		name := m.Text(w.src)
		body := block.ChildByFieldName("body", w.lang)
		lit, pathNode, ok := w.rubyFirstStringArg(c)
		switch {
		case name == "namespace" && ok:
			w.sinatraIn(body, prefix+lit, depth+1)
		case sinatraVerbs[name] && ok:
			w.out = append(w.out, ts.Tag{
				Kind: "definition.function", Name: SinatraHandlerName(name, prefix, lit),
				Range: c.Range(), NameRange: pathNode.Range(),
			})
			locals := map[string]bool{}
			w.declared(block, locals)
			if body != nil {
				w.uses(body, locals)
			}
		case !sinatraVerbs[name]:
			// configure, helpers, a conditional block: routes inside it are
			// declared under the same prefix.
			w.sinatraIn(body, prefix, depth+1)
		}
	}
}

// rubyFirstStringArg returns a call's first argument when it is a string
// literal with no interpolation.
func (w *rubyBare) rubyFirstStringArg(call *ts.Node) (string, *ts.Node, bool) {
	args := call.ChildByFieldName("arguments", w.lang)
	if args == nil || args.NamedChildCount() == 0 {
		return "", nil, false
	}
	s := args.NamedChild(0)
	if s.Type(w.lang) != "string" {
		return "", nil, false
	}
	var b strings.Builder
	for i := 0; i < s.NamedChildCount(); i++ {
		p := s.NamedChild(i)
		switch p.Type(w.lang) {
		case "string_content", "escape_sequence":
			b.WriteString(p.Text(w.src))
		default:
			return "", nil, false
		}
	}
	return b.String(), s, true
}
