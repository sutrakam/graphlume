package callableflow

import (
	ts "github.com/odvcencio/gotreesitter"
)

// funcTypes are the node types that open a function scope, across the
// grammars read.
var funcTypes = map[string]bool{
	"function_declaration":           true, // JavaScript, TypeScript, Go
	"generator_function_declaration": true,
	"function_expression":            true,
	"function":                       true,
	"generator_function":             true,
	"arrow_function":                 true,
	"method_definition":              true,
	"function_definition":            true, // Python
	"lambda":                         true,
	"method_declaration":             true, // Go
	"func_literal":                   true,
}

func (a *analysis) isJS() bool {
	switch a.lang {
	case "javascript", "jsx", "typescript", "tsx":
		return true
	}
	return false
}

// walk records n and its descendants. It returns false once the work budget
// is spent.
func (a *analysis) walk(n *ts.Node, sc int) bool {
	if !a.spend(1) {
		return false
	}
	t := a.typ(n)
	if funcTypes[t] {
		sc = a.openScope(n, t, sc)
	} else {
		a.record(n, t, sc)
	}
	for _, c := range namedChildren(n) {
		if !a.walk(c, sc) {
			return false
		}
	}
	return true
}

func (a *analysis) openScope(n *ts.Node, t string, parent int) int {
	s := scope{parent: parent, line: int(n.StartPoint().Row) + 1, declared: map[string]bool{}}
	if nm := a.field(n, "name"); nm != nil {
		s.name = a.text(nm)
	} else {
		s.name = a.nameHint[n.StartByte()]
	}
	switch t {
	case "method_definition", "method_declaration":
		s.method = true
	case "function_definition":
		s.method = a.inPythonClass(n)
	}
	if ps := a.field(n, "parameters"); ps != nil {
		s.params = a.paramNames(ps)
	} else if p := a.field(n, "parameter"); p != nil && a.typ(p) == "identifier" {
		s.params = []string{a.text(p)}
	}
	for _, p := range s.params {
		if p != "" {
			s.declared[p] = true
		}
	}
	a.scopes = append(a.scopes, s)
	return len(a.scopes) - 1
}

// inPythonClass reports whether a Python def is written directly in a class
// body, decorated or not.
func (a *analysis) inPythonClass(n *ts.Node) bool {
	p := n.Parent()
	if p != nil && a.typ(p) == "decorated_definition" {
		p = p.Parent()
	}
	if p == nil || a.typ(p) != "block" {
		return false
	}
	p = p.Parent()
	return p != nil && a.typ(p) == "class_definition"
}

// paramNames lists a parameter list's plain names in order, "" for a
// parameter without one (a pattern, a splat, a type alone).
func (a *analysis) paramNames(list *ts.Node) []string {
	var out []string
	for _, c := range namedChildren(list) {
		switch a.typ(c) {
		case "comment":
		case "identifier":
			out = append(out, a.text(c))
		case "required_parameter", "optional_parameter":
			out = append(out, a.identText(a.field(c, "pattern")))
		case "assignment_pattern":
			out = append(out, a.identText(a.field(c, "left")))
		case "default_parameter", "typed_default_parameter":
			out = append(out, a.identText(a.field(c, "name")))
		case "typed_parameter":
			var name string
			if c.NamedChildCount() > 0 {
				name = a.identText(c.NamedChild(0))
			}
			out = append(out, name)
		case "parameter_declaration", "variadic_parameter_declaration":
			before := len(out)
			for j := 0; j < c.ChildCount(); j++ {
				if c.FieldNameForChild(j, a.tl) == "name" {
					out = append(out, a.identText(c.Child(j)))
				}
			}
			if len(out) == before {
				out = append(out, "")
			}
		default:
			out = append(out, "")
		}
	}
	return out
}

func (a *analysis) identText(n *ts.Node) string {
	if n == nil || a.typ(n) != "identifier" {
		return ""
	}
	return a.text(n)
}

func (a *analysis) declare(sc int, name string) {
	if name != "" {
		a.scopes[sc].declared[name] = true
	}
}

// declarePattern declares every plain name bound by a destructuring pattern.
func (a *analysis) declarePattern(sc int, n *ts.Node) {
	if n == nil {
		return
	}
	switch a.typ(n) {
	case "identifier", "shorthand_property_identifier_pattern":
		a.declare(sc, a.text(n))
		return
	}
	for _, c := range namedChildren(n) {
		a.declarePattern(sc, c)
	}
}

func (a *analysis) assignTo(sc int, lhs *ts.Node, rhs *ts.Node) {
	if lhs == nil || rhs == nil {
		return
	}
	switch t := a.typ(lhs); {
	case t == "identifier":
		a.assigns = append(a.assigns, assign{scope: sc, lhsVar: a.text(lhs), rhs: rhs})
	case a.isMember(t):
		if p := a.property(lhs); p != nil {
			a.assigns = append(a.assigns, assign{scope: sc, lhs: fieldKey(a.text(p)), rhs: rhs})
		}
	}
}

// pairwise assigns the i-th right-hand expression to the i-th left-hand one
// when both sides list the same number.
func (a *analysis) pairwise(sc int, left, right *ts.Node, declare bool) {
	if left == nil {
		return
	}
	if declare {
		a.declarePattern(sc, left)
	}
	if right == nil || left.NamedChildCount() != right.NamedChildCount() {
		return
	}
	for i := 0; i < left.NamedChildCount(); i++ {
		a.assignTo(sc, left.NamedChild(i), right.NamedChild(i))
	}
}

// record notes the assignment, store or call n is, if any.
func (a *analysis) record(n *ts.Node, t string, sc int) {
	switch t {
	case "variable_declarator": // JavaScript, TypeScript
		name, value := a.field(n, "name"), a.field(n, "value")
		if name == nil {
			return
		}
		if a.typ(name) != "identifier" {
			a.declarePattern(sc, name)
			return
		}
		if value != nil && funcTypes[a.typ(value)] {
			a.nameHint[value.StartByte()] = a.text(name)
			return
		}
		a.declare(sc, a.text(name))
		if value != nil {
			a.assignTo(sc, name, value)
		}
	case "assignment_expression": // JavaScript, TypeScript
		a.assignTo(sc, a.field(n, "left"), a.field(n, "right"))
	case "assignment": // Python
		left := a.field(n, "left")
		if left == nil {
			return
		}
		if a.typ(left) == "identifier" {
			a.declare(sc, a.text(left))
			a.assignTo(sc, left, a.field(n, "right"))
		} else if a.isMember(a.typ(left)) {
			a.assignTo(sc, left, a.field(n, "right"))
		} else {
			a.declarePattern(sc, left)
		}
	case "short_var_declaration": // Go
		a.pairwise(sc, a.field(n, "left"), a.field(n, "right"), true)
	case "assignment_statement": // Go
		a.pairwise(sc, a.field(n, "left"), a.field(n, "right"), false)
	case "var_spec": // Go
		var names []*ts.Node
		for j := 0; j < n.ChildCount(); j++ {
			if n.FieldNameForChild(j, a.tl) == "name" {
				names = append(names, n.Child(j))
			}
		}
		for _, nm := range names {
			a.declarePattern(sc, nm)
		}
		if v := a.field(n, "value"); v != nil && v.NamedChildCount() == len(names) {
			for i, nm := range names {
				a.assignTo(sc, nm, v.NamedChild(i))
			}
		}
	case "pair": // JavaScript object literal
		if !a.isJS() {
			return
		}
		if k := a.field(n, "key"); k != nil {
			switch a.typ(k) {
			case "property_identifier", "identifier":
				if v := a.field(n, "value"); v != nil {
					a.assigns = append(a.assigns, assign{scope: sc, lhs: fieldKey(a.text(k)), rhs: v})
				}
			}
		}
	case "shorthand_property_identifier": // JavaScript {name}
		if a.isJS() {
			a.assigns = append(a.assigns, assign{scope: sc, lhs: fieldKey(a.text(n)), rhs: n})
		}
	case "keyed_element": // Go composite literal
		if a.lang != "go" || n.NamedChildCount() != 2 {
			return
		}
		k, v := unwrapElement(a, n.NamedChild(0)), unwrapElement(a, n.NamedChild(1))
		if k == nil || v == nil {
			return
		}
		switch a.typ(k) {
		case "identifier", "field_identifier":
			a.assigns = append(a.assigns, assign{scope: sc, lhs: fieldKey(a.text(k)), rhs: v})
		}
	case "call_expression", "call":
		fn := a.field(n, "function")
		if fn == nil {
			return
		}
		c := call{scope: sc, callee: fn}
		if args := a.field(n, "arguments"); args != nil {
			for _, x := range namedChildren(args) {
				switch a.typ(x) {
				case "comment":
				case "keyword_argument":
					if nm := a.field(x, "name"); nm != nil {
						c.args = append(c.args, arg{keyword: a.text(nm), value: a.field(x, "value")})
					}
				default:
					c.args = append(c.args, arg{value: x})
				}
			}
		}
		a.calls = append(a.calls, c)
	}
}

// unwrapElement reads through Go's literal_element wrapper.
func unwrapElement(a *analysis, n *ts.Node) *ts.Node {
	if n != nil && a.typ(n) == "literal_element" && n.NamedChildCount() == 1 {
		return n.NamedChild(0)
	}
	return n
}

// namedChildren lists n's named children in order, in one pass. A loop of
// NamedChild(i) up to NamedChildCount() costs time quadratic in the number of
// children, since each call counts from the first child again, and none of
// it counts against the work budget.
func namedChildren(n *ts.Node) []*ts.Node {
	if n == nil {
		return nil
	}
	var out []*ts.Node
	for _, c := range n.Children() {
		if c != nil && c.IsNamed() {
			out = append(out, c)
		}
	}
	return out
}
