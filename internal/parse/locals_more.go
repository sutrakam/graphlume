package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// The local declarations of D, Fortran, Starlark, Squirrel and Cairo, for
// locals.go. CUDA is read as C++ is.

// ---- D

var (
	dScopes = map[string]bool{
		"block_statement": true, "for_statement": true, "foreach_statement": true, "case_statement": true,
		"if_statement": true, "while_statement": true, "function_literal": true,
	}
	dTop = map[string]bool{"aggregate_body": true, "module_def": true, "source_file": true, "template_declaration": true}
)

// visitD places the parameters and locals of functions, and the functions and
// types declared in them. A local holds from its declaration to the end of its
// block; a nested function sees itself.
func (t *localTracker) visitD(n *ts.Node) {
	switch t.typ(n) {
	case "function_declaration", "constructor":
		if list := firstChildOfType(n, t.w.lang, "parameters"); list != nil {
			t.dParameters(list, list.StartByte(), n.EndByte())
		}
		t.dNested(n)
	case "class_declaration", "struct_declaration", "union_declaration", "interface_declaration", "enum_declaration":
		t.dNested(n)
	case "function_literal":
		t.dLiteral(n)
	case "auto_declaration", "variable_declaration", "manifest_constant", "alias_declaration":
		scope := t.enclosing(n, dScopes, dTop)
		if scope == nil {
			return
		}
		eachNamed(n, func(c *ts.Node) {
			switch t.typ(c) {
			case "declarator", "manifest_declarator", "alias_initializer":
				t.add(firstChildOfType(c, t.w.lang, "identifier"), c.EndByte(), scope.EndByte(), localValue)
			}
		})
		if t.typ(n) == "auto_declaration" {
			t.add(firstChildOfType(n, t.w.lang, "identifier"), n.EndByte(), scope.EndByte(), localValue)
		}
	case "foreach_statement":
		body := n.NamedChild(n.NamedChildCount() - 1)
		eachNamed(n, func(c *ts.Node) {
			if t.typ(c) == "foreach_type" {
				t.add(firstChildOfType(c, t.w.lang, "identifier"), body.StartByte(), n.EndByte(), localValue)
			}
		})
	case "catch_statement":
		t.add(firstChildOfType(n, t.w.lang, "identifier"), n.StartByte(), n.EndByte(), localValue)
	case "if_condition":
		// `if (auto x = f())`: x holds in what the condition guards, not in the
		// else.
		p := n.Parent()
		if p == nil || n.NamedChildCount() < 2 {
			return
		}
		end := p.EndByte()
		if c := t.field(p, "consequence"); c != nil {
			end = c.EndByte()
		}
		t.add(firstChildOfType(n, t.w.lang, "identifier"), n.EndByte(), end, localValue)
	}
}

func (t *localTracker) dParameters(list *ts.Node, from, to uint32) {
	eachNamed(list, func(p *ts.Node) {
		if t.typ(p) == "parameter" {
			t.add(firstChildOfType(p, t.w.lang, "identifier"), from, to, localValue)
		}
	})
}

func (t *localTracker) dNested(n *ts.Node) {
	if scope := t.enclosing(n, dScopes, dTop); scope != nil {
		t.add(firstChildOfType(n, t.w.lang, "identifier"), n.StartByte(), scope.EndByte(), localValue)
	}
}

// dLiteral records the parameters of a function literal. The grammar writes
// those of `(int a, b) => ...` as children of the literal itself, a parameter
// with no type (`(a) => ...`) as a type, and the body last.
func (t *localTracker) dLiteral(n *ts.Node) {
	if list := firstChildOfType(n, t.w.lang, "parameters"); list != nil {
		t.dParameters(list, n.StartByte(), n.EndByte())
		return
	}
	var kids []*ts.Node
	eachNamed(n, func(c *ts.Node) { kids = append(kids, c) })
	returns := false
	for i := 0; i+1 < len(kids); i++ {
		switch t.typ(kids[i]) {
		case "delegate", "function":
			returns = t.typ(kids[i+1]) == "type"
		case "identifier":
			t.add(kids[i], n.StartByte(), n.EndByte(), localValue)
		case "type":
			if returns {
				returns = false // `delegate int(...)`: what the literal returns
				continue
			}
			if name := kids[i].NamedChild(0); t.typ(kids[i+1]) != "identifier" && kids[i].NamedChildCount() == 1 && t.typ(name) == "identifier" {
				t.add(name, n.StartByte(), n.EndByte(), localValue)
			}
		}
	}
}

// ---- Fortran

var (
	fortranUnits = map[string]bool{
		"function": true, "subroutine": true, "module_procedure": true, "program": true, "module": true, "submodule": true,
		"block_construct": true, "associate_statement": true,
	}
	fortranNotScope = map[string]bool{"derived_type_definition": true}
)

// visitFortran places what a program unit declares. `a(i)` is written the same
// for an array and a function, and only the declaration tells them apart:
//
//	real :: square(10)     an array, and so is what `square(i) = x` assigns to
//	subroutine s(f)        a dummy argument: a procedure the caller chose, or a value
//	real, external :: f    a procedure outside every module, never the one of the
//	real :: f              same name in the module around this one
//
// A declaration holds in its whole unit, and in the procedures the unit contains.
func (t *localTracker) visitFortran(n *ts.Node) {
	typ := t.typ(n)
	switch typ {
	case "function_statement", "subroutine_statement":
		unit := n.Parent()
		eachNamed(t.field(n, "parameters"), func(p *ts.Node) {
			if t.typ(p) == "identifier" {
				t.add(p, unit.StartByte(), unit.EndByte(), localValue)
			}
		})
		return
	case "association":
		t.fortranHolds(n, t.field(n, "name"), true)
		return
	case "assignment_statement":
		if left := t.field(n, "left"); t.typ(left) == "call_expression" {
			t.fortranHolds(n, left.NamedChild(0), true)
		}
		return
	case "variable_group":
		eachNamed(n, func(d *ts.Node) {
			if t.typ(d) == "sized_declarator" {
				t.fortranHolds(n, d.NamedChild(0), true)
			}
		})
		return
	case "variable_declaration", "variable_modification":
	default:
		return
	}
	value := false
	eachNamed(n, func(c *ts.Node) {
		switch t.typ(c) {
		case "type_qualifier":
			switch q := strings.ToLower(t.w.text(c)); {
			case strings.HasPrefix(q, "dimension"), q == "allocatable", q == "pointer", q == "parameter":
				value = true
			}
		case "procedure":
			value = firstChildOfType(c, t.w.lang, "procedure_attribute") != nil && strings.Contains(strings.ToLower(t.w.text(c)), "pointer")
		}
	})
	t.eachField(n, "declarator", func(d *ts.Node) {
		isValue := value
		for t.typ(d) == "sized_declarator" || t.typ(d) == "init_declarator" || t.typ(d) == "pointer_init_declarator" {
			isValue = true
			d = d.NamedChild(0)
		}
		t.fortranHolds(n, d, isValue)
	})
}

// fortranHolds records a name declared by the statement n for the unit around it.
// A name that is not known to be a value may be typed there as an external
// procedure is, and hides only a procedure of the file it cannot be.
func (t *localTracker) fortranHolds(n, name *ts.Node, value bool) {
	if t.typ(name) != "identifier" {
		return
	}
	unit := t.enclosing(n, fortranUnits, fortranNotScope)
	if unit == nil {
		return
	}
	text := t.key(t.w.text(name))
	for p := unit; p != nil; p = p.Parent() {
		// Inside a function its own name is its result, and calls it.
		if t.typ(p) == "function" {
			if own := fortranUnitName(p, t.w.lang, t.w.src, "function"); own != nil && t.key(t.w.text(own)) == text {
				return
			}
		}
	}
	if !value && !t.fortranHidesProcedure(text, unit) {
		return
	}
	for _, have := range t.names[text] {
		if have.from == unit.StartByte() && have.to == unit.EndByte() {
			return // `a(1) = x; a(2) = y`: one name, however often it is assigned
		}
	}
	t.add(name, unit.StartByte(), unit.EndByte(), localValue)
}

// fortranHidesProcedure reports whether the file defines a procedure of the name
// only in units other than the declaring one, where none of them is what a
// declaration of an external procedure means.
func (t *localTracker) fortranHidesProcedure(name string, unit *ts.Node) bool {
	if t.procedures == nil {
		t.procedures = map[string][]uint32{}
		root := unit
		for root.Parent() != nil {
			root = root.Parent()
		}
		t.fortranProcedures(root, fortranOutside)
	}
	owners := t.procedures[name]
	for _, at := range owners {
		if at == fortranOutside || at == unit.StartByte() {
			return false
		}
	}
	return len(owners) > 0
}

// fortranOutside is the owner of a procedure written outside every unit.
const fortranOutside = ^uint32(0)

func (t *localTracker) fortranProcedures(n *ts.Node, owner uint32) {
	for _, c := range n.Children() {
		switch typ := t.typ(c); typ {
		case "function", "subroutine":
			if name := fortranUnitName(c, t.w.lang, t.w.src, typ); name != nil {
				k := t.key(t.w.text(name))
				t.procedures[k] = append(t.procedures[k], owner)
			}
			t.fortranProcedures(c, c.StartByte())
		case "module", "submodule", "program", "module_procedure":
			t.fortranProcedures(c, c.StartByte())
		case "internal_procedures":
			t.fortranProcedures(c, owner)
		}
	}
}

// ---- Starlark

var starlarkFuncs = map[string]bool{"function_definition": true}

// visitStarlark follows Python: a name a function binds anywhere is local to
// the whole function, and a comprehension or a lambda holds its own names.
func (t *localTracker) visitStarlark(n *ts.Node) {
	switch t.typ(n) {
	case "function_definition", "lambda":
		body := t.field(n, "body")
		if body == nil {
			return
		}
		eachNamed(t.field(n, "parameters"), func(p *ts.Node) {
			if name := t.field(p, "name"); name != nil {
				p = name
			}
			t.starlarkPattern(p, body)
		})
		if name := t.field(n, "name"); name != nil {
			if fn := t.enclosing(n, starlarkFuncs, nil); fn != nil {
				t.starlarkPattern(name, t.field(fn, "body"))
			}
		}
	case "assignment", "for_statement":
		if fn := t.enclosing(n, starlarkFuncs, nil); fn != nil {
			t.starlarkPattern(t.field(n, "left"), t.field(fn, "body"))
		}
	case "for_in_clause":
		t.starlarkPattern(t.field(n, "left"), n.Parent())
	}
}

func (t *localTracker) starlarkPattern(n, scope *ts.Node) {
	if scope == nil {
		return
	}
	switch t.typ(n) {
	case "identifier":
		t.add(n, scope.StartByte(), scope.EndByte(), localValue)
	case "pattern_list", "tuple_pattern", "list_pattern", "list_splat_pattern", "dictionary_splat_pattern":
		eachNamed(n, func(c *ts.Node) { t.starlarkPattern(c, scope) })
	}
}

// ---- Squirrel

var (
	squirrelScopes = map[string]bool{"block": true, "for_statement": true}
	squirrelTop    = map[string]bool{"script": true}
)

// visitSquirrel places parameters, `local` names, loop variables and caught
// errors. A `function f() {}` in a function adds a slot to `this`, and is no local.
func (t *localTracker) visitSquirrel(n *ts.Node) {
	switch t.typ(n) {
	case "function_declaration", "anonymous_function", "lambda_expression", "member_declaration":
		eachNamed(firstChildOfType(n, t.w.lang, "parameters"), func(p *ts.Node) {
			if t.typ(p) == "parameter" {
				t.add(firstChildOfType(p, t.w.lang, "identifier"), n.StartByte(), n.EndByte(), localValue)
			}
		})
	case "local_declaration":
		scope := t.enclosing(n, squirrelScopes, squirrelTop)
		if scope == nil {
			return
		}
		value := false
		for _, c := range n.Children() {
			switch {
			case c == nil:
			case !c.IsNamed():
				value = t.w.text(c) == "="
			case t.typ(c) == "identifier" && !value:
				if t.w.text(c) == "function" {
					t.squirrelLocalFunction(n, scope)
					return
				}
				t.add(c, n.EndByte(), scope.EndByte(), localValue)
			}
		}
	case "foreach_statement":
		for _, f := range []string{"index", "value"} {
			t.add(t.field(n, f), n.StartByte(), n.EndByte(), localValue)
		}
	case "catch_statement":
		t.add(firstChildOfType(n, t.w.lang, "identifier"), n.StartByte(), n.EndByte(), localValue)
	}
}

// squirrelLocalFunction reads `local function f(x) { ... }`, which the grammar
// takes for a local named `function`, a call `f(x)` and a block. The call is the
// declaration's own head: it is placed at the statement, so that it hides itself.
func (t *localTracker) squirrelLocalFunction(n, scope *ts.Node) {
	head := n.NextSibling()
	if t.typ(head) != "call_expression" {
		return
	}
	name := t.field(head, "function")
	if t.typ(name) != "identifier" {
		return
	}
	if text := t.key(t.w.text(name)); t.used[text] {
		t.names[text] = append(t.names[text], localName{from: n.StartByte(), to: scope.EndByte(), at: n.StartByte()})
	}
	if body := head.NextSibling(); t.typ(body) == "block" {
		eachNamed(firstChildOfType(head, t.w.lang, "call_args"), func(p *ts.Node) {
			if t.typ(p) == "identifier" {
				t.add(p, body.StartByte(), body.EndByte(), localValue)
			}
		})
	}
}

// ---- Cairo

// visitCairo places a function's parameters, which the grammar writes with no
// field, and reads the patterns, which are Rust's.
func (t *localTracker) visitCairo(n *ts.Node) {
	if t.typ(n) != "function_definition" {
		t.visitRust(n)
		return
	}
	eachNamed(n, func(p *ts.Node) {
		if t.typ(p) == "parameter" {
			t.add(firstChildOfType(p, t.w.lang, "identifier"), n.StartByte(), n.EndByte(), localValue)
		}
	})
}
