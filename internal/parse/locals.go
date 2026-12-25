package parse

import (
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"

	ts "github.com/odvcencio/gotreesitter"
)

// # Which declaration a bare name means
//
//	function f(fs) {
//	  for (const send of fs) send();   // the loop's send
//	  send();                          // the file's send
//	}
//
// The scopes shape.go keeps are functions and types. A block is not one there,
// so a name declared in a block was either missed, and its calls went to a
// function outside, or was taken for the whole function. This file records,
// for each local declaration, the exact part of the file it holds in, and
// answers what a bare name written at one position means:
//
//   - a value (a parameter, a loop variable, a caught error, a closure the
//     index has no definition for): the call names no definition;
//   - a definition nested in a function or a block: that definition, and no
//     other of the name;
//   - an import made there (`const { send } = require("./a")`): the import;
//   - none of the file's local declarations, although it has some of that
//     name: something outside them, and never one of them.
//
// Where a declaration begins to hold is the language's own rule. A `let` of
// JavaScript holds in its whole block (a use above it is an error, not a use of
// the outer name) and a `var` in its whole function; Go, Rust, C++, R and Lua
// bind from the end of the statement on, so the call before it, or on its own
// right side, still means the outer name.
//
// A name no declaration here mentions is not judged, and keeps the answer
// shape.go gives it. Names declared at the top of a file are not local.

// localKind says what a local declaration binds its name to.
type localKind uint8

const (
	// localValue is a value, or a definition when a definition tag names it.
	localValue localKind = iota
	// localImport is a name an import statement of the block binds.
	localImport
	// localUnknown is a name whose value may be a function the index knows
	// under another name (Lua's `local f = M.f`). It hides the outer name
	// from this file's rules and is left to the resolver's own.
	localUnknown
	// localPlain is a value that is known to be no function, in a language
	// that looks a called name up among functions only (R). It hides nothing.
	localPlain
)

// localName is one declaration: the part of the file [from, to) it holds in
// and where its name is written.
type localName struct {
	from, to, at uint32
	kind         localKind
	// def is true when a definition tag names the declaration.
	def bool
}

// localLanguages are the languages whose local declarations are placed.
var localLanguages = map[string]bool{
	"javascript": true, "typescript": true, "tsx": true, "go": true, "rust": true,
	"c": true, "cpp": true, "scala": true, "r": true, "lua": true, "dart": true,
	"cuda": true, "d": true, "fortran": true, "starlark": true, "squirrel": true, "cairo": true,
}

// localTracker collects the local declarations of one file while shape.go
// walks it.
type localTracker struct {
	w *shWalker

	// used holds the names some reference of the file is written with. The
	// others are not worth recording.
	used map[string]bool

	// defs holds the positions of the names definition tags captured.
	defs map[uint32]bool

	names map[string][]localName

	// opaque holds the bodies of nested Rust functions, which see the items
	// around them and none of the values.
	opaque [][2]uint32

	// requires are the nested JavaScript declarations that hold a require, each
	// with the part of the file its names hold in.
	requires []nestedRequire

	// procedures holds, for each Fortran procedure name of the file, where the
	// units that define it start. See fortranHidesProcedure.
	procedures map[string][]uint32
}

type nestedRequire struct {
	declarator, scope *ts.Node
}

func newLocalTracker(w *shWalker, tags []ts.Tag) *localTracker {
	if !localLanguages[w.language] {
		return nil
	}
	t := &localTracker{w: w, used: make(map[string]bool, 64), defs: make(map[uint32]bool, 64), names: map[string][]localName{}}
	for _, tag := range tags {
		if strings.HasPrefix(tag.Kind, "definition") {
			t.defs[tag.NameRange.StartByte] = true
		} else {
			t.used[t.key(tag.Name)] = true
		}
	}
	return t
}

// key is the form a name is compared in. Fortran does not tell cases apart.
func (t *localTracker) key(name string) string {
	if t.w.language == "fortran" {
		return strings.ToLower(name)
	}
	return name
}

// add records one declared name.
func (t *localTracker) add(name *ts.Node, from, to uint32, kind localKind) {
	if name == nil || from >= to {
		return
	}
	text := t.key(t.w.text(name))
	if !t.used[text] {
		return
	}
	at := name.StartByte()
	for _, have := range t.names[text] {
		if have.at == at {
			return
		}
	}
	t.names[text] = append(t.names[text], localName{from: from, to: to, at: at, kind: kind, def: t.defs[at]})
}

// lookup returns the declaration a name written at a position means. known is
// false when the file declares no local of the name; ok is false when it does
// and none of them holds at the position.
func (t *localTracker) lookup(name string, at uint32) (l localName, ok, known bool) {
	if t == nil {
		return localName{}, false, false
	}
	entries := t.names[t.key(name)]
	for _, e := range entries {
		if at < e.from || at >= e.to || at == e.at || e.kind == localPlain {
			continue
		}
		if !e.def && t.hidden(e, at) {
			continue
		}
		if !ok || nearerLocal(e, l) {
			l, ok = e, true
		}
	}
	return l, ok, len(entries) > 0
}

// nearerLocal reports whether a is the nearer of two declarations that both
// hold at one position: the one whose part of the file ends first, and of two
// in one block the later. Two that hold in exactly the same part are one name
// declared twice; the definition is what a call of it runs.
func nearerLocal(a, b localName) bool {
	if a.to != b.to {
		return a.to < b.to
	}
	if a.from != b.from {
		return a.from > b.from
	}
	return a.def && !b.def
}

func (t *localTracker) hidden(e localName, at uint32) bool {
	for _, r := range t.opaque {
		if r[0] <= at && at < r[1] && !(r[0] <= e.from && e.to <= r[1]) {
			return true
		}
	}
	return false
}

// declaredAt reports whether the tracker placed the declaration whose name is
// written at a position.
func (t *localTracker) declaredAt(name string, at uint32) bool {
	for _, e := range t.names[t.key(name)] {
		if e.at == at {
			return true
		}
	}
	return false
}

// visit records what a node declares.
func (t *localTracker) visit(n *ts.Node) {
	switch t.w.language {
	case "javascript", "typescript", "tsx":
		t.visitScript(n)
	case "go":
		t.visitGo(n)
	case "rust":
		t.visitRust(n)
	case "c", "cpp", "cuda":
		t.visitC(n)
	case "scala":
		t.visitScala(n)
	case "r":
		t.visitR(n)
	case "lua":
		t.visitLua(n)
	case "dart":
		t.visitDart(n)
	case "d":
		t.visitD(n)
	case "fortran":
		t.visitFortran(n)
	case "starlark":
		t.visitStarlark(n)
	case "squirrel":
		t.visitSquirrel(n)
	case "cairo":
		t.visitCairo(n)
	}
}

func (t *localTracker) typ(n *ts.Node) string {
	if n == nil {
		return ""
	}
	return n.Type(t.w.lang)
}

func (t *localTracker) field(n *ts.Node, name string) *ts.Node {
	if n == nil {
		return nil
	}
	return n.ChildByFieldName(name, t.w.lang)
}

// eachField calls fn for every child of n that carries a field name.
func (t *localTracker) eachField(n *ts.Node, name string, fn func(*ts.Node)) {
	for i := 0; i < n.ChildCount(); i++ {
		if c := n.Child(i); c != nil && c.IsNamed() && n.FieldNameForChild(i, t.w.lang) == name {
			fn(c)
		}
	}
}

func eachNamed(n *ts.Node, fn func(*ts.Node)) {
	if n == nil {
		return
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c != nil {
			fn(c)
		}
	}
}

// has reports whether one of n's own tokens is the text.
func (t *localTracker) has(n *ts.Node, token string) bool {
	for i := 0; i < n.ChildCount(); i++ {
		if c := n.Child(i); c != nil && !c.IsNamed() && t.w.text(c) == token {
			return true
		}
	}
	return false
}

// enclosing returns the nearest node above n whose type is in within, or nil
// when one in outside, or the root, comes first.
func (t *localTracker) enclosing(n *ts.Node, within, outside map[string]bool) *ts.Node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		typ := t.typ(p)
		if within[typ] {
			return p
		}
		if outside[typ] {
			return nil
		}
	}
	return nil
}

// ---- JavaScript and TypeScript

var (
	scriptScopes = map[string]bool{"statement_block": true, "for_statement": true, "switch_body": true, "class_static_block": true}
	scriptFuncs  = map[string]bool{
		"function_declaration": true, "function_expression": true, "function": true, "arrow_function": true, "method_definition": true,
		"generator_function": true, "generator_function_declaration": true,
	}
	scriptTop = map[string]bool{"program": true}
)

func (t *localTracker) visitScript(n *ts.Node) {
	typ := t.typ(n)
	switch typ {
	case "lexical_declaration", "variable_declaration":
		var scope *ts.Node
		if typ == "lexical_declaration" {
			scope = t.enclosing(n, scriptScopes, scriptTop)
		} else if fn := t.enclosing(n, scriptFuncs, nil); fn != nil {
			scope = t.field(fn, "body")
		}
		if scope == nil {
			return
		}
		eachNamed(n, func(d *ts.Node) {
			if t.typ(d) != "variable_declarator" {
				return
			}
			kind := localValue
			if _, _, ok := requireTarget(t.field(d, "value"), t.w.lang, t.w.src); ok {
				kind = localImport
				t.requires = append(t.requires, nestedRequire{d, scope})
			}
			t.scriptPattern(t.field(d, "name"), scope.StartByte(), scope.EndByte(), kind)
		})
	case "for_in_statement":
		// `for (x of xs)` with no keyword assigns a variable declared
		// elsewhere.
		switch {
		case t.has(n, "const"), t.has(n, "let"):
			t.scriptPattern(t.field(n, "left"), n.StartByte(), n.EndByte(), localValue)
		case t.has(n, "var"):
			if fn := t.enclosing(n, scriptFuncs, nil); fn != nil && t.field(fn, "body") != nil {
				body := t.field(fn, "body")
				t.scriptPattern(t.field(n, "left"), body.StartByte(), body.EndByte(), localValue)
			}
		}
	case "catch_clause":
		t.scriptPattern(t.field(n, "parameter"), n.StartByte(), n.EndByte(), localValue)
	case "function_declaration", "generator_function_declaration", "class_declaration", "abstract_class_declaration",
		"interface_declaration", "type_alias_declaration", "enum_declaration":
		if scope := t.enclosing(n, scriptScopes, scriptTop); scope != nil {
			if name := t.field(n, "name"); name != nil && t.defs[name.StartByte()] {
				t.add(name, scope.StartByte(), scope.EndByte(), localValue)
			}
		}
	}
	if !scriptFuncs[typ] {
		return
	}
	t.scriptPattern(t.field(n, "parameter"), n.StartByte(), n.EndByte(), localValue)
	params := t.field(n, "parameters")
	if params == nil {
		return
	}
	eachNamed(params, func(p *ts.Node) {
		if pattern := t.field(p, "pattern"); pattern != nil {
			p = pattern
		}
		t.scriptPattern(p, params.StartByte(), n.EndByte(), localValue)
	})
}

func (t *localTracker) scriptPattern(n *ts.Node, from, to uint32, kind localKind) {
	switch t.typ(n) {
	case "identifier", "shorthand_property_identifier_pattern":
		t.add(n, from, to, kind)
	case "object_pattern", "array_pattern", "rest_pattern":
		eachNamed(n, func(c *ts.Node) { t.scriptPattern(c, from, to, kind) })
	case "pair_pattern":
		t.scriptPattern(t.field(n, "value"), from, to, kind)
	case "object_assignment_pattern", "assignment_pattern":
		t.scriptPattern(t.field(n, "left"), from, to, kind)
	}
}

// ---- Go

var (
	goScopes = map[string]bool{
		"block": true, "type_case": true, "expression_case": true, "default_case": true, "communication_case": true,
		"if_statement": true, "for_statement": true, "expression_switch_statement": true, "type_switch_statement": true,
	}
	goTop = map[string]bool{"source_file": true}
)

func (t *localTracker) visitGo(n *ts.Node) {
	switch t.typ(n) {
	case "function_declaration", "method_declaration", "func_literal":
		body := t.field(n, "body")
		if body == nil {
			return
		}
		for _, f := range []string{"receiver", "parameters", "result"} {
			eachNamed(t.field(n, f), func(p *ts.Node) {
				if s := t.typ(p); s == "parameter_declaration" || s == "variadic_parameter_declaration" {
					t.eachField(p, "name", func(name *ts.Node) { t.add(name, body.StartByte(), body.EndByte(), localValue) })
				}
			})
		}
	case "range_clause":
		if loop := n.Parent(); loop != nil && t.has(n, ":=") {
			t.goNames(t.field(n, "left"), n.EndByte(), loop.EndByte())
		}
	case "receive_statement":
		if c := n.Parent(); c != nil && t.has(n, ":=") {
			t.goNames(t.field(n, "left"), n.EndByte(), c.EndByte())
		}
	case "type_switch_statement":
		if alias := t.field(n, "alias"); alias != nil {
			t.goNames(alias, alias.EndByte(), n.EndByte())
		}
	case "short_var_declaration":
		if scope := t.enclosing(n, goScopes, goTop); scope != nil {
			t.goNames(t.field(n, "left"), n.EndByte(), scope.EndByte())
		}
	case "var_spec", "const_spec":
		if scope := t.enclosing(n, goScopes, goTop); scope != nil {
			t.eachField(n, "name", func(name *ts.Node) { t.add(name, n.EndByte(), scope.EndByte(), localValue) })
		}
	case "type_spec":
		if scope := t.enclosing(n, goScopes, goTop); scope != nil {
			t.add(t.field(n, "name"), n.StartByte(), scope.EndByte(), localValue)
		}
	}
}

func (t *localTracker) goNames(list *ts.Node, from, to uint32) {
	eachNamed(list, func(c *ts.Node) {
		if t.typ(c) == "identifier" {
			t.add(c, from, to, localValue)
		}
	})
}

// ---- Rust

var (
	rustBlocks = map[string]bool{"block": true}
	rustTop    = map[string]bool{"declaration_list": true, "source_file": true}
)

func (t *localTracker) visitRust(n *ts.Node) {
	typ := t.typ(n)
	switch typ {
	case "function_item", "closure_expression":
		body := t.field(n, "body")
		if body == nil {
			return
		}
		eachNamed(t.field(n, "parameters"), func(p *ts.Node) {
			if t.typ(p) == "parameter" {
				p = t.field(p, "pattern")
			}
			t.rustPattern(p, body.StartByte(), body.EndByte())
		})
		if typ == "function_item" {
			if scope := t.enclosing(n, rustBlocks, rustTop); scope != nil {
				t.opaque = append(t.opaque, [2]uint32{body.StartByte(), body.EndByte()})
				t.add(t.field(n, "name"), scope.StartByte(), scope.EndByte(), localValue)
			}
		}
	case "struct_item":
		if scope := t.enclosing(n, rustBlocks, rustTop); scope != nil {
			t.add(t.field(n, "name"), scope.StartByte(), scope.EndByte(), localValue)
		}
	case "let_declaration":
		if scope := t.enclosing(n, rustBlocks, rustTop); scope != nil {
			t.rustPattern(t.field(n, "pattern"), n.EndByte(), scope.EndByte())
		}
	case "let_condition":
		// `if let P = v && c { ... }`: what the condition binds holds in the
		// rest of it and in the block it guards, not in the else.
		for p := n.Parent(); p != nil; p = p.Parent() {
			end := uint32(0)
			switch t.typ(p) {
			case "let_chain", "binary_expression", "parenthesized_expression", "match_pattern":
				continue
			case "if_expression":
				if c := t.field(p, "consequence"); c != nil {
					end = c.EndByte()
				}
			case "while_expression", "match_arm":
				end = p.EndByte()
			}
			t.rustPattern(t.field(n, "pattern"), n.EndByte(), end)
			return
		}
	case "for_expression":
		if body := t.field(n, "body"); body != nil {
			t.rustPattern(t.field(n, "pattern"), body.StartByte(), body.EndByte())
		}
	case "match_arm":
		pattern := t.field(n, "pattern")
		if pattern == nil {
			return
		}
		t.rustPattern(pattern, pattern.StartByte(), n.EndByte())
	}
}

func (t *localTracker) rustPattern(n *ts.Node, from, to uint32) {
	switch t.typ(n) {
	case "identifier", "shorthand_field_identifier":
		// A capitalised name in a pattern is a constant or a unit struct the
		// value is compared with, not a new variable.
		if text := t.w.text(n); text != "" && (text[0] < 'A' || text[0] > 'Z') {
			t.add(n, from, to, localValue)
		}
	case "field_pattern":
		if p := t.field(n, "pattern"); p != nil {
			t.rustPattern(p, from, to)
		} else {
			t.rustPattern(t.field(n, "name"), from, to)
		}
	case "tuple_struct_pattern", "struct_pattern":
		typ := t.field(n, "type")
		eachNamed(n, func(c *ts.Node) {
			if typ == nil || c.StartByte() != typ.StartByte() {
				t.rustPattern(c, from, to)
			}
		})
	case "match_pattern":
		cond := t.field(n, "condition")
		eachNamed(n, func(c *ts.Node) {
			if cond == nil || c.StartByte() != cond.StartByte() {
				t.rustPattern(c, from, to)
			}
		})
	case "tuple_pattern", "captured_pattern", "ref_pattern", "mut_pattern", "reference_pattern", "slice_pattern", "or_pattern":
		eachNamed(n, func(c *ts.Node) { t.rustPattern(c, from, to) })
	}
}

// ---- C and C++

var (
	cScopes = map[string]bool{
		"compound_statement": true, "for_statement": true, "for_range_loop": true, "if_statement": true,
		"while_statement": true, "switch_statement": true, "case_statement": true,
	}
	cTop = map[string]bool{
		"translation_unit": true, "declaration_list": true, "field_declaration_list": true, "namespace_definition": true,
	}
)

func (t *localTracker) visitC(n *ts.Node) {
	switch t.typ(n) {
	case "function_definition":
		for d := t.field(n, "declarator"); d != nil; d = t.field(d, "declarator") {
			if t.typ(d) == "function_declarator" {
				t.cParameters(t.field(d, "parameters"), n.EndByte())
				return
			}
			if t.typ(d) == "reference_declarator" {
				// The grammar gives `T& f()` no field for what it wraps.
				if inner := d.NamedChild(0); inner != nil && t.typ(inner) == "function_declarator" {
					t.cParameters(t.field(inner, "parameters"), n.EndByte())
				}
				return
			}
		}
	case "lambda_expression":
		t.cParameters(t.field(t.field(n, "declarator"), "parameters"), n.EndByte())
	case "catch_clause":
		t.cParameters(t.field(n, "parameters"), n.EndByte())
	case "for_range_loop":
		if body := t.field(n, "body"); body != nil {
			t.cDeclarator(t.field(n, "declarator"), body.StartByte(), body.EndByte())
		}
	case "declaration":
		scope := t.enclosing(n, cScopes, cTop)
		if scope == nil {
			return
		}
		t.eachField(n, "declarator", func(d *ts.Node) {
			if t.typ(d) == "function_declarator" && t.typ(t.field(d, "declarator")) != "parenthesized_declarator" {
				return // `int f(int);` declares a function that is defined elsewhere
			}
			t.cDeclarator(d, d.EndByte(), scope.EndByte())
		})
	}
}

func (t *localTracker) cParameters(list *ts.Node, to uint32) {
	if list == nil {
		return
	}
	eachNamed(list, func(p *ts.Node) {
		switch t.typ(p) {
		case "parameter_declaration", "optional_parameter_declaration", "variadic_parameter_declaration":
			t.cDeclarator(t.field(p, "declarator"), list.StartByte(), to)
		}
	})
}

// cDeclarator records the name a declarator declares, under its pointers,
// references, arrays and initialiser.
func (t *localTracker) cDeclarator(d *ts.Node, from, to uint32) {
	for depth := 0; d != nil && depth < 12; depth++ {
		switch t.typ(d) {
		case "identifier":
			t.add(d, from, to, localValue)
			return
		case "structured_binding_declarator":
			eachNamed(d, func(c *ts.Node) {
				if t.typ(c) == "identifier" {
					t.add(c, from, to, localValue)
				}
			})
			return
		}
		next := t.field(d, "declarator")
		if next == nil {
			// A reference, a parenthesis and a pack hold it with no field.
			switch t.typ(d) {
			case "reference_declarator", "parenthesized_declarator", "variadic_declarator", "pointer_declarator":
				for i := d.NamedChildCount() - 1; i >= 0 && next == nil; i-- {
					if c := d.NamedChild(i); c != nil && (t.typ(c) == "identifier" || strings.HasSuffix(t.typ(c), "declarator")) {
						next = c
					}
				}
			}
		}
		d = next
	}
}

// ---- Scala

var (
	scalaBlocks = map[string]bool{"block": true, "indented_block": true, "case_clause": true, "lambda_expression": true}
	scalaTop    = map[string]bool{"template_body": true, "compilation_unit": true}
)

func (t *localTracker) visitScala(n *ts.Node) {
	switch t.typ(n) {
	case "function_definition":
		t.eachField(n, "parameters", func(list *ts.Node) {
			eachNamed(list, func(p *ts.Node) {
				if t.typ(p) == "parameter" {
					t.add(t.field(p, "name"), list.StartByte(), n.EndByte(), localValue)
				}
			})
		})
		if scope := t.enclosing(n, scalaBlocks, scalaTop); scope != nil {
			t.add(t.field(n, "name"), scope.StartByte(), scope.EndByte(), localValue)
		}
	case "val_definition", "var_definition":
		if scope := t.enclosing(n, scalaBlocks, scalaTop); scope != nil {
			t.scalaPattern(t.field(n, "pattern"), scope.StartByte(), scope.EndByte())
		}
	case "lambda_expression":
		params := t.field(n, "parameters")
		if t.typ(params) == "identifier" {
			t.add(params, n.StartByte(), n.EndByte(), localValue)
			return
		}
		eachNamed(params, func(b *ts.Node) {
			if name := t.field(b, "name"); name != nil {
				b = name
			}
			if t.typ(b) == "identifier" {
				t.add(b, n.StartByte(), n.EndByte(), localValue)
			}
		})
	case "enumerator":
		loop := t.enclosing(n, map[string]bool{"for_expression": true}, scalaTop)
		if loop != nil && n.NamedChildCount() > 1 {
			t.scalaPattern(n.NamedChild(0), n.EndByte(), loop.EndByte())
		}
	case "case_clause":
		t.scalaPattern(t.field(n, "pattern"), n.StartByte(), n.EndByte())
	}
}

func (t *localTracker) scalaPattern(n *ts.Node, from, to uint32) {
	switch t.typ(n) {
	case "identifier":
		// A capitalised name in a pattern is a constant the value is compared
		// with.
		if text := t.w.text(n); text != "" && (text[0] < 'A' || text[0] > 'Z') {
			t.add(n, from, to, localValue)
		}
	case "typed_pattern":
		t.scalaPattern(t.field(n, "pattern"), from, to)
	case "capture_pattern":
		t.scalaPattern(t.field(n, "name"), from, to)
		t.scalaPattern(t.field(n, "pattern"), from, to)
	case "case_class_pattern":
		t.eachField(n, "pattern", func(c *ts.Node) { t.scalaPattern(c, from, to) })
	case "tuple_pattern", "alternative_pattern":
		eachNamed(n, func(c *ts.Node) { t.scalaPattern(c, from, to) })
	case "infix_pattern":
		t.scalaPattern(t.field(n, "left"), from, to)
		t.scalaPattern(t.field(n, "right"), from, to)
	}
}

// ---- R

var rFuncs = map[string]bool{"function_definition": true}

// rPlain are the values that are never functions. R looks a called name up
// among functions only, so a local that holds one of these does not hide the
// function: `c <- 3; c(1, 2)`.
var rPlain = map[string]bool{
	"float": true, "integer": true, "complex": true, "string": true, "true": true, "false": true,
	"na": true, "inf": true, "nan": true, "unary_operator": true, "binary_operator": true,
}

func (t *localTracker) visitR(n *ts.Node) {
	switch t.typ(n) {
	case "function_definition":
		eachNamed(t.field(n, "parameters"), func(p *ts.Node) {
			if t.typ(p) == "parameter" && t.typ(t.field(p, "name")) == "identifier" {
				t.add(t.field(p, "name"), n.StartByte(), n.EndByte(), t.rValueKind(t.field(p, "default"), ""))
			}
		})
	case "for_statement":
		fn, body := t.enclosing(n, rFuncs, nil), t.field(n, "body")
		if fn != nil && body != nil && t.typ(t.field(n, "variable")) == "identifier" {
			t.add(t.field(n, "variable"), body.StartByte(), fn.EndByte(), localValue)
		}
	case "binary_operator":
		var name, value *ts.Node
		switch {
		case t.has(n, "<-"), t.has(n, "="):
			name, value = t.field(n, "lhs"), t.field(n, "rhs")
		case t.has(n, "->"):
			name, value = t.field(n, "rhs"), t.field(n, "lhs")
		default:
			return
		}
		if t.typ(name) != "identifier" || value == nil {
			return
		}
		if fn := t.enclosing(n, rFuncs, nil); fn != nil {
			t.add(name, n.EndByte(), fn.EndByte(), t.rValueKind(value, t.w.text(name)))
		}
	}
}

// rValueKind says what an R local's value makes its name. `names <- names(x)`
// holds what the function returned, which is not the function again.
func (t *localTracker) rValueKind(value *ts.Node, name string) localKind {
	if value == nil {
		return localValue
	}
	if rPlain[t.typ(value)] {
		return localPlain
	}
	if f := t.field(value, "function"); f != nil && t.typ(value) == "call" && t.w.text(f) == name {
		return localPlain
	}
	return localValue
}

// ---- Lua

var (
	luaBlocks = map[string]bool{"block": true}
	luaTop    = map[string]bool{"chunk": true}
)

func (t *localTracker) visitLua(n *ts.Node) {
	switch t.typ(n) {
	case "function_declaration", "function_definition":
		eachNamed(t.field(n, "parameters"), func(p *ts.Node) {
			if t.typ(p) == "identifier" {
				t.add(p, n.StartByte(), n.EndByte(), localValue)
			}
		})
		if name := t.field(n, "name"); t.typ(n) == "function_declaration" && t.typ(name) == "identifier" {
			if t.has(n, "local") {
				if end := t.luaBlockEnd(n); end != 0 {
					t.add(name, n.StartByte(), end, localValue)
				}
			} else if l, ok, _ := t.lookup(t.w.text(name), n.StartByte()); ok {
				// `function g() end` where g is a local assigns that local.
				t.add(name, n.StartByte(), l.to, localValue)
			}
		}
	case "for_statement":
		body, clause := t.field(n, "body"), t.field(n, "clause")
		if body == nil || clause == nil {
			return
		}
		add := func(c *ts.Node) {
			if t.typ(c) == "identifier" {
				t.add(c, body.StartByte(), body.EndByte(), localValue)
			}
		}
		t.eachField(clause, "name", add)
		if first := clause.NamedChild(0); t.typ(first) == "variable_list" {
			eachNamed(first, add)
		}
	case "variable_declaration":
		end := t.luaBlockEnd(n)
		stmt := n.NamedChild(0)
		if end == 0 || t.typ(stmt) != "assignment_statement" {
			return
		}
		var names, values []*ts.Node
		eachNamed(stmt, func(c *ts.Node) {
			switch t.typ(c) {
			case "variable_list":
				eachNamed(c, func(v *ts.Node) { names = append(names, v) })
			case "expression_list":
				eachNamed(c, func(v *ts.Node) { values = append(values, v) })
			}
		})
		for i, name := range names {
			if t.typ(name) == "identifier" {
				var value *ts.Node
				if i < len(values) {
					value = values[i]
				}
				t.add(name, n.EndByte(), end, t.luaValueKind(value))
			}
		}
	}
}

// luaValueKind says what a Lua local's first value makes its name.
func (t *localTracker) luaValueKind(value *ts.Node) localKind {
	switch t.typ(value) {
	case "function_definition", "table_constructor", "number", "string", "true", "false", "binary_expression", "unary_expression":
		return localValue
	case "function_call":
		if callee := value.NamedChild(0); t.typ(callee) == "identifier" && t.w.text(callee) == "require" {
			return localImport
		}
		return localValue
	}
	return localUnknown
}

// luaBlockEnd is where the block a statement is in ends, or 0 for a statement
// at the top of the file. The condition of a `repeat` sees its body's locals.
func (t *localTracker) luaBlockEnd(n *ts.Node) uint32 {
	block := t.enclosing(n, luaBlocks, luaTop)
	if block == nil {
		return 0
	}
	if p := block.Parent(); t.typ(p) == "repeat_statement" {
		return p.EndByte()
	}
	return block.EndByte()
}

// ---- Dart

var (
	dartBlocks = map[string]bool{"block": true, "switch_block": true}
	dartTop    = map[string]bool{"class_body": true, "program": true}
)

// visitDart places local functions only. A local value is known to shape.go,
// whose answer comes first.
func (t *localTracker) visitDart(n *ts.Node) {
	if t.typ(n) != "local_function_declaration" {
		return
	}
	scope := t.enclosing(n, dartBlocks, dartTop)
	if scope == nil {
		return
	}
	for c := n.NamedChild(0); c != nil; c = c.NamedChild(0) {
		if t.typ(c) != "function_signature" {
			continue
		}
		eachNamed(c, func(id *ts.Node) {
			if t.typ(id) == "identifier" && t.defs[id.StartByte()] {
				t.add(id, scope.StartByte(), scope.EndByte(), localValue)
			}
		})
		return
	}
}

// ---- What the walk's answers are changed to

// localLink is what the local declarations of a file say one reference means.
type localLink struct {
	// def is the start byte of the name of the nested definition the
	// reference reaches, or 0.
	def uint32
	// owner is, for a call written on a type nested in a function, the start
	// byte of that type's name, or 0.
	owner uint32
	// outside is true when the file nests definitions of the name in functions
	// or blocks and the reference is outside all of them.
	outside bool
}

// placeCall settles what a call written with a bare name reaches, or what the
// type it is made on is, and returns its shape accordingly.
func (w *shWalker) placeCall(tag ts.Tag, shape callShape, facts *shapeFacts) callShape {
	at := tag.NameRange.StartByte
	if w.locals == nil || shape.notCall {
		return shape
	}
	switch shape.kind {
	case model.ReceiverBare:
	case model.ReceiverType, model.ReceiverName:
		if l, ok, _ := w.locals.lookup(shape.receiver, at); ok && l.def && shape.from == 0 && namedAnonymous[w.language] {
			facts.link(at, localLink{owner: l.at})
		}
		return shape
	default:
		return shape
	}
	if end := int(tag.NameRange.EndByte); w.language == "rust" && end < len(w.src) && w.src[end] == '!' {
		return shape // a macro is no value and no function
	}
	l, ok, known := w.locals.lookup(tag.Name, at)
	switch {
	case !known:
	case !ok:
		if shape.indirect && w.boundAtTracked(w.scopeOf(at), tag.Name) {
			shape = callShape{kind: shape.kind}
		}
		if w.locals.defines(tag.Name) {
			facts.link(at, localLink{outside: true})
		}
	case l.kind == localImport:
		shape = callShape{kind: shape.kind}
	case l.kind == localUnknown:
	case l.def:
		if w.language == "dart" && shape.indirect {
			break // a value shape.go placed is nearer than a function placed here
		}
		shape = callShape{kind: shape.kind}
		facts.link(at, localLink{def: l.at})
	case !shape.indirect:
		shape = callShape{kind: shape.kind, indirect: true}
	}
	return shape
}

// placeUse settles which nested definition a reference that is no call names:
// a type in an annotation, a component in markup.
func (w *shWalker) placeUse(tag ts.Tag, facts *shapeFacts) {
	at := int(tag.NameRange.StartByte)
	if w.locals == nil || !namedAnonymous[w.language] || at > 0 && w.src[at-1] == '.' {
		return
	}
	l, ok, known := w.locals.lookup(tag.Name, tag.NameRange.StartByte)
	switch {
	case ok && l.def:
		facts.link(tag.NameRange.StartByte, localLink{def: l.at})
	case known && !ok && w.locals.defines(tag.Name):
		facts.link(tag.NameRange.StartByte, localLink{outside: true})
	}
}

func (f *shapeFacts) link(at uint32, l localLink) {
	if f.links == nil {
		f.links = make(map[uint32]localLink, 8)
	}
	f.links[at] = l
}

// defines reports whether a definition of the name is nested somewhere in the
// file.
func (t *localTracker) defines(name string) bool {
	for _, e := range t.names[t.key(name)] {
		if e.def {
			return true
		}
	}
	return false
}

// noteDeclaration remembers where the declaration a scope holds is written.
func (w *shWalker) noteDeclaration(scope int, name shName) {
	if w.locals == nil || !w.locals.used[name.text] {
		return
	}
	k := scopedName{scope, name.text}
	if _, seen := w.declAt[k]; seen {
		return
	}
	if w.declAt == nil {
		w.declAt = make(map[scopedName]uint32, 32)
	}
	w.declAt[k] = name.at
}

type scopedName struct {
	scope int
	name  string
}

// boundAtTracked reports whether the declaration lookupBinding finds for a
// name is one the tracker placed. The tracker's answer that nothing holds here
// then covers it.
func (w *shWalker) boundAtTracked(scope int, name string) bool {
	for s := scope; s >= 0; s = w.scopes[s].parent {
		if _, ok := w.scopes[s].decls[name]; ok {
			at, noted := w.declAt[scopedName{s, name}]
			return noted && w.locals.declaredAt(name, at)
		}
	}
	return false
}

// # The scope of an anonymous function
//
//	it("reads",  () => { class Foo {} })
//	it("writes", () => { class Foo {} })
//
// An anonymous function has no name to qualify what it defines by, and is left
// out of a qualified name: `Foo`, as if it stood at the top of the file. Where
// that would give two definitions one name, or give a definition a name the
// file also uses for something outside it, the function is named by what it is
// passed to and, from the second one on, by its place among those:
//
//	<it>.<locals>.Foo
//	<it#2>.<locals>.Foo
//
// A function handed to a wrapper whose result a variable holds takes the
// variable's name: `const Tabs = forwardRef((p) => { function pick() {} })`
// is Tabs.<locals>.pick. No line number is part of a name, so an edit elsewhere
// in the file does not rename anything.

// namedAnonymous are the languages whose anonymous functions are named so.
var namedAnonymous = map[string]bool{"javascript": true, "typescript": true, "tsx": true, "dart": true}

// nameAnonymousScopes names the anonymous functions that need a name, before
// any definition is qualified.
func (w *shWalker) nameAnonymousScopes(tags []ts.Tag, facts *shapeFacts) {
	if w.locals == nil || !namedAnonymous[w.language] || !w.anonymous {
		return
	}
	outside := map[string]bool{}
	for _, tag := range tags {
		if facts.links[tag.NameRange.StartByte].outside {
			outside[tag.Name] = true
		}
	}
	type owner struct {
		scope int
		same  bool
	}
	first := map[string]*owner{}
	named := map[int]bool{}
	mark := func(scope int) {
		for s := scope; s > 0; s = w.scopes[s].parent {
			if sc := &w.scopes[s]; sc.fn != nil {
				named[s] = true
			}
		}
	}
	for _, tag := range tags {
		if !strings.HasPrefix(tag.Kind, "definition") {
			continue
		}
		scope := w.scopeOf(tag.NameRange.StartByte)
		if outside[tag.Name] {
			mark(scope)
		}
		q := w.qualifiedName(tag, scope)
		have, seen := first[q]
		switch {
		case !seen:
			first[q] = &owner{scope: scope, same: true}
		case have.scope != scope && w.anonymousChain(have.scope) != w.anonymousChain(scope):
			mark(scope)
			if have.same {
				have.same = false
				mark(have.scope)
			}
		}
	}
	count := map[scopedName]int{}
	for s := range w.scopes {
		if !named[s] {
			continue
		}
		parent := w.scopes[s].parent
		for parent > 0 && w.scopes[parent].name == "" {
			parent = w.scopes[parent].parent
		}
		label := w.anonymousLabel(w.scopes[s].fn)
		k := scopedName{parent, label}
		count[k]++
		if n := count[k]; n > 1 {
			label = strings.TrimSuffix(label, ">")
			label += "#" + strconv.Itoa(n)
			if strings.HasPrefix(label, "<") {
				label += ">"
			}
		}
		w.scopes[s].name = label
	}
}

// inNamedAnonymous reports whether a scope is in an anonymous function that
// was given a name.
func (w *shWalker) inNamedAnonymous(scope int) bool {
	s := w.anonymousChain(scope)
	return s > 0 && w.scopes[s].name != ""
}

// anonymousChain identifies the anonymous functions around a scope by the
// innermost of them.
func (w *shWalker) anonymousChain(scope int) int {
	for s := scope; s > 0; s = w.scopes[s].parent {
		if w.scopes[s].fn != nil {
			return s
		}
	}
	return 0
}

// anonymousLabel names an anonymous function by the call it is an argument of.
func (w *shWalker) anonymousLabel(fn *ts.Node) string {
	const none = "<anonymous>"
	args := fn.Parent()
	for i := 0; args != nil && i < 3 && args.Type(w.lang) != "arguments"; i++ {
		args = args.Parent()
	}
	if args == nil || args.Type(w.lang) != "arguments" {
		return none
	}
	var callee string
	if call := args.Parent(); call != nil && call.Type(w.lang) == "call_expression" {
		if d := call.Parent(); d != nil && d.Type(w.lang) == "variable_declarator" {
			if name := d.ChildByFieldName("name", w.lang); name != nil && name.Type(w.lang) == "identifier" {
				return w.text(name)
			}
		}
		if f := call.ChildByFieldName("function", w.lang); f != nil {
			callee = w.text(f)
		}
	} else {
		// Dart writes the callee before its arguments, as a sibling.
		i := int(args.StartByte())
		j := i
		for j > 0 && isNameByte(w.src[j-1]) {
			j--
		}
		callee = string(w.src[j:i])
	}
	i := len(callee)
	for i > 0 && isNameByte(callee[i-1]) {
		i--
	}
	if callee = callee[i:]; !isIdentifier(callee) {
		return none
	}
	return "<" + callee + ">"
}

// dartBodyName returns the name in the signature written before a Dart
// function body, or nil for a function expression's.
func (w *shWalker) dartBodyName(body *ts.Node) *ts.Node {
	sig := body.PrevSibling()
	for sig != nil && !sig.IsNamed() {
		sig = sig.PrevSibling()
	}
	for depth := 0; sig != nil && depth < 4 && strings.HasSuffix(sig.Type(w.lang), "_signature"); depth++ {
		var inner, name *ts.Node
		for i := 0; i < sig.NamedChildCount(); i++ {
			c := sig.NamedChild(i)
			switch {
			case strings.HasSuffix(c.Type(w.lang), "_signature"):
				inner = c
			case c.Type(w.lang) == "identifier":
				name = c // the last: `Shape.circle` is the constructor circle
			}
		}
		if name != nil {
			return name
		}
		sig = inner
	}
	return nil
}

// nestedDefinition is where a definition starts and what it is.
type nestedDefinition struct {
	at   model.Position
	kind model.EntityKind
}

// nestedLink is a reference, by its index, and what its name means.
type nestedLink struct {
	ref int
	localLink
}

// linkNested writes on each linked reference where the definition it reaches
// starts. It runs when every definition of the file is known: a reference may
// come first, and a definition may have been dropped, or read as a variable. A
// call of a name that no definition is left for is a call of a local value.
func linkNested(refs []Reference, links []nestedLink, defs map[uint32]nestedDefinition) {
	for _, l := range links {
		r := &refs[l.ref]
		at := l.def
		if at == 0 {
			at = l.owner
		}
		d, ok := defs[at]
		switch d.kind {
		case model.KindVariable, model.KindConstant, model.KindField:
			ok = false
		}
		switch {
		case ok:
			r.Nested, r.NestedOwner, r.Value = l.def != 0, l.owner != 0, d.at
		case l.def != 0 && isCallTag(r.Kind) && !strings.HasSuffix(r.Kind, IndirectCallSuffix):
			r.Kind += IndirectCallSuffix
		}
	}
}

func isNameByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// dartSigned reports whether a Dart node is a function with a signature of its
// own, whose body is then the scope.
func (w *shWalker) dartSigned(n *ts.Node) bool {
	return w.language == "dart" && n.NamedChildCount() > 0 && n.NamedChild(0).Type(w.lang) == "function_signature"
}
