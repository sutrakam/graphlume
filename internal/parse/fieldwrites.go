package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// WriteKind is the reference kind of an assignment target: the name written
// to by `x.f = v`, `x.f += v`, `x.f++` or a bare `v = ...` of a module-level
// variable. The resolver records such a reference as a WRITES edge instead of
// REFERENCES, which is what lets the writers action answer "who writes this
// field". Reads stay ordinary references.
const WriteKind = "reference.write"

// RecordsWrites reports whether fieldWrites reads language, named as the index
// names it.
func RecordsWrites(language string) bool {
	switch language {
	case "go", "typescript", "tsx", "javascript":
		return true
	}
	return false
}

// fieldWrites reads the assignment targets of a Go, TypeScript, TSX or
// JavaScript tree. A declaration (`x := 1`, `const x = 1`) is not a write; a
// compound assignment and an increment are. Nil for any other language.
//
// A bare identifier is emitted as a write too: whether it names a
// module-level variable or a local is the resolver's question, and a name that
// binds to no symbol produces no edge.
func (p *genericParser) fieldWrites(tree *ts.Tree, src []byte) (out []Reference) {
	var targets func(n *ts.Node) []*ts.Node
	switch p.entry.Name {
	case "go":
		targets = p.goWriteTargets
	case "typescript", "tsx", "javascript":
		targets = p.tsWriteTargets
	default:
		return nil
	}
	if tree == nil {
		return nil
	}
	defer recoverPanic()
	root := tree.RootNode()
	if root == nil {
		return nil
	}
	var walk func(n *ts.Node, depth int)
	walk = func(n *ts.Node, depth int) {
		if n == nil || depth > 400 {
			return
		}
		for _, t := range targets(n) {
			if ref, ok := p.writeReference(t, src); ok {
				out = append(out, ref)
			}
		}
		for _, kid := range n.Children() {
			walk(kid, depth+1)
		}
	}
	walk(root, 0)
	return out
}

func (p *genericParser) goWriteTargets(n *ts.Node) []*ts.Node {
	switch n.Type(p.lang) {
	case "assignment_statement":
		left := n.ChildByFieldName("left", p.lang)
		if left == nil {
			return nil
		}
		if left.Type(p.lang) != "expression_list" {
			return []*ts.Node{left}
		}
		var out []*ts.Node
		for i := 0; i < left.NamedChildCount(); i++ {
			out = append(out, left.NamedChild(i))
		}
		return out
	case "inc_statement", "dec_statement":
		if n.NamedChildCount() > 0 {
			return []*ts.Node{n.NamedChild(0)}
		}
	}
	return nil
}

func (p *genericParser) tsWriteTargets(n *ts.Node) []*ts.Node {
	switch n.Type(p.lang) {
	case "assignment_expression", "augmented_assignment_expression":
		if left := n.ChildByFieldName("left", p.lang); left != nil {
			return []*ts.Node{left}
		}
	case "update_expression":
		if arg := n.ChildByFieldName("argument", p.lang); arg != nil {
			return []*ts.Node{arg}
		}
	}
	return nil
}

// writeReference turns one assignment target into a reference, or reports
// false for a target that names nothing a symbol could be (an index, a
// dereference, a destructuring pattern).
func (p *genericParser) writeReference(t *ts.Node, src []byte) (Reference, bool) {
	for t != nil && t.Type(p.lang) == "parenthesized_expression" && t.NamedChildCount() == 1 {
		t = t.NamedChild(0)
	}
	if t == nil {
		return Reference{}, false
	}
	ref := Reference{Kind: WriteKind, Range: toRange(t.Range()), ReceiverKind: model.ReceiverBare}
	switch t.Type(p.lang) {
	case "identifier":
		ref.Name = t.Text(src)
	case "selector_expression", "member_expression":
		field := t.ChildByFieldName("field", p.lang)
		if field == nil {
			field = t.ChildByFieldName("property", p.lang)
		}
		obj := t.ChildByFieldName("operand", p.lang)
		if obj == nil {
			obj = t.ChildByFieldName("object", p.lang)
		}
		if field == nil || obj == nil {
			return Reference{}, false
		}
		ref.Name = field.Text(src)
		ref.Receiver = strings.TrimSpace(obj.Text(src))
		switch ot := obj.Type(p.lang); {
		case ot == "this" || ref.Receiver == "this":
			ref.ReceiverKind = model.ReceiverSelf
		case ot == "identifier":
			ref.ReceiverKind = model.ReceiverName
		case ot == "selector_expression" || ot == "member_expression":
			ref.ReceiverKind = model.ReceiverPath
		default:
			ref.Receiver, ref.ReceiverKind = model.OpaqueReceiver, model.ReceiverExpr
		}
	default:
		return Reference{}, false
	}
	if ref.Name == "" || ref.Name == "_" {
		return Reference{}, false
	}
	return ref, true
}
