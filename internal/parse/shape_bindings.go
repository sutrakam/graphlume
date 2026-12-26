package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// writtenBindings are the nodes, beside declarations, that name a local and
// write its type next to it: `for (Pt p : ps)`, `foreach (Pt p in ps)`,
// `o instanceof Pt p`, `case Pt p ->`. They read as statements, expressions and
// patterns, not as declarations. C#'s patterns are declarations already.
var writtenBindings = map[string]map[string]bool{
	"java":    {"enhanced_for_statement": true, "instanceof_expression": true, "type_pattern": true},
	"c_sharp": {"foreach_statement": true},
	"cpp":     {"for_range_loop": true},
	"cuda":    {"for_range_loop": true},
}

// typedLoops are the ones whose variable holds in that statement only.
var typedLoops = map[string]bool{"enhanced_for_statement": true, "foreach_statement": true, "for_range_loop": true}

// declareLambdaParameters names the parameters a Java or C# lambda writes
// without a type (`t -> t.id()`). Each is a value of its own, of a type nothing
// here states, and not the local a loop elsewhere in the method calls t.
func (w *shWalker) declareLambdaParameters(n *ts.Node, scope int) {
	if (w.language != "java" && w.language != "c_sharp") || n.Type(w.lang) != "lambda_expression" {
		return
	}
	params := w.field(n, "parameters")
	if params == nil {
		return
	}
	if params.NamedChildCount() == 0 {
		if name := w.text(params); isIdentifier(name) {
			w.bind(scope, name, "")
		}
		return
	}
	for i := 0; i < params.NamedChildCount(); i++ {
		if p := params.NamedChild(i); p != nil && p.NamedChildCount() == 0 && isIdentifier(w.text(p)) {
			w.bind(scope, w.text(p), "")
		}
	}
}

// declareWritten binds the local such a node names to the type it writes. One
// that writes none (`for (var p : ps)`) still names a local, of a type nothing
// here states, and so withdraws the type another loop gave the same name.
func (w *shWalker) declareWritten(n *ts.Node, scope int) {
	var name, typ *ts.Node
	switch n.Type(w.lang) {
	case "instanceof_expression":
		name, typ = w.field(n, "name"), w.field(n, "right")
	case "type_pattern":
		// Its children are the type and the name, in that order, with no field.
		if k := n.NamedChildCount(); k >= 2 {
			name, typ = n.NamedChild(k-1), n.NamedChild(k-2)
		}
	case "foreach_statement":
		name, typ = w.field(n, "left"), w.field(n, "type")
	case "for_range_loop":
		name, typ = w.field(n, "declarator"), w.field(n, "type")
	default:
		name, typ = w.field(n, "name"), w.field(n, "type")
	}
	if name == nil {
		return
	}
	names := w.declaredNames(name, nil, 0)
	if len(names) != 1 {
		return
	}
	stated, args := "", ""
	if typ != nil && typ.Type(w.lang) != "placeholder_type_specifier" {
		stated = normalizeType(w.text(typ))
		args = w.statedTypeArgs(w.text(typ), stated)
	}
	if _, done := w.declared[names[0].at]; done {
		return
	}
	w.declared[names[0].at] = struct{}{}
	target := w.bindingScope(scope, false)
	w.bind(target, names[0].text, stated)
	w.bindArgs(target, names[0].text, stated, args)
}

// dartCascades reads what each call of a cascade is made on. `repo..open()
// ..close()` calls both on repo, and `Repo()..open()` on the Repo it built: the
// text the first `..` follows, which the grammar leaves as siblings before the
// cascade's sections. A call further along a section (`..add(1).close()`) is
// made on what the one before it returned and is left as it was.
func (w *shWalker) dartCascades(root *ts.Node, facts *shapeFacts) {
	if !strings.Contains(string(w.src), "..") {
		return
	}
	var walk func(n *ts.Node, depth int)
	walk = func(n *ts.Node, depth int) {
		if n == nil || depth > shapeMaxDepth {
			return
		}
		var before []*ts.Node
		on, inRun := "", false
		for _, c := range n.Children() {
			if c == nil {
				continue
			}
			if c.Type(w.lang) != "cascade_section" {
				before, inRun = append(before, c), false
				walk(c, depth+1)
				continue
			}
			if !inRun {
				on, inRun = w.dartCascadeTarget(before), true
			}
			if sel := firstChildOfType(c, w.lang, "cascade_selector"); sel != nil && on != "" {
				if name := firstChildOfType(sel, w.lang, "identifier"); name != nil {
					if _, isCall := facts.calls[name.StartByte()]; isCall {
						facts.calls[name.StartByte()] = dartCascadeShape(on)
					}
				}
			}
			walk(c, depth+1)
		}
	}
	walk(root, 0)
}

// dartCascadeTarget is the text of the expression that ends the given nodes:
// one primary and the selectors after it.
func (w *shWalker) dartCascadeTarget(before []*ts.Node) string {
	i := len(before) - 1
	for i >= 0 && strings.HasSuffix(before[i].Type(w.lang), "selector") {
		i--
	}
	if i < 0 || !before[i].IsNamed() {
		return ""
	}
	return strings.TrimSpace(string(w.src[before[i].StartByte():before[len(before)-1].EndByte()]))
}

// dartBuilt matches a construction and nothing after it: `Repo(1, x)`,
// `p.Repo()` with an
// import's prefix, `new Repo()`. Group 1 is the type.
var dartBuilt = relazy.New(`^(?:(?:new|const)\s+)?(?:[a-z_]\w*\.)?([A-Z]\w*)(?:<[^()]*>)?\(`)

// dartCascadeShape is the receiver of a call in a cascade on the given
// expression. `Repo()..open()` states the type it builds.
func dartCascadeShape(on string) callShape {
	if m := dartBuilt.FindStringSubmatchIndex(on); m != nil && closingParen(on, m[1]-1) == len(on)-1 {
		return callShape{kind: model.ReceiverType, receiver: on[m[2]:m[3]]}
	}
	return classifyReceiver("dart", on, ".")
}

// closingParen is the offset of the parenthesis that closes the one at open,
// or -1. A string literal that holds a parenthesis makes it miss, which leaves
// the expression unread.
func closingParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// dartEndsValue reports whether nothing but cascades follows a node.
func dartEndsValue(n *ts.Node, lang *ts.Language) bool {
	next := n.NextSibling()
	return next == nil || next.Type(lang) == "cascade_section"
}
