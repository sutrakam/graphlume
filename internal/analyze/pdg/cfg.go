package pdg

import (
	"fmt"
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// pend is an edge waiting for its target: from a node, on a branch.
type pend struct {
	from  int
	label string
}

// ctl is an enclosing loop or switch: the breaks and continues that leave
// it, linked once their target exists.
type ctl struct {
	loop bool
	brk  []pend
	cont []pend
}

type builder struct {
	sp     *spec
	tl     *ts.Language
	src    []byte
	nodes  []Node
	ctls   []*ctl
	work   int
	budget int
	over   bool
}

const (
	entryNode = 0
	exitNode  = 1
)

// buildFunc builds the graph of one function node. A function with no body
// (an interface or abstract method) gives nil.
func buildFunc(sp *spec, tl *ts.Language, src []byte, n *ts.Node, budget int) *Func {
	body := n.ChildByFieldName("body", tl)
	if body == nil || !sp.blocks[body.Type(tl)] {
		return nil
	}
	fn := &Func{Name: funcName(n, tl, src), Line: int(n.StartPoint().Row) + 1, EndLine: int(n.EndPoint().Row) + 1}
	b := &builder{sp: sp, tl: tl, src: src, budget: budget}
	b.nodes = append(b.nodes,
		Node{Kind: KindEntry, Line: fn.Line, EndLine: fn.EndLine, Text: "entry of " + fn.Name, Defs: b.params(n)},
		Node{Kind: KindExit, Line: fn.EndLine, EndLine: fn.EndLine, Text: "exit of " + fn.Name})
	outs := b.seq(body, []pend{{from: entryNode}})
	b.link(outs, exitNode)
	if b.over {
		return skip(fn, fmt.Sprintf("%s: over the per-function budget of %d work units", SkippedMark, budget))
	}
	fn.Nodes = b.nodes
	if !fn.solve() {
		return skip(fn, fmt.Sprintf("%s: %d statements and their definitions are over the dataflow bound", SkippedMark, len(fn.Nodes)))
	}
	return fn
}

func skip(fn *Func, reason string) *Func {
	fn.Skipped, fn.SkipReason = true, reason
	fn.Nodes, fn.cdeps, fn.defs, fn.reachIn = nil, nil, nil, nil
	return fn
}

func funcName(n *ts.Node, tl *ts.Language, src []byte) string {
	if nm := n.ChildByFieldName("name", tl); nm != nil {
		return nm.Text(src)
	}
	if p := n.Parent(); p != nil {
		switch p.Type(tl) {
		case "variable_declarator", "pair", "assignment_expression":
			for _, f := range []string{"name", "key", "left"} {
				if nm := p.ChildByFieldName(f, tl); nm != nil {
					return nm.Text(src)
				}
			}
		}
	}
	if n.Type(tl) == "func_literal" {
		return "func literal"
	}
	return "(anonymous)"
}

func (b *builder) spend(n int) bool {
	b.work += n
	if b.work > b.budget {
		b.over = true
	}
	return !b.over
}

func (b *builder) typ(n *ts.Node) string { return n.Type(b.tl) }

func (b *builder) field(n *ts.Node, name string) *ts.Node {
	if n == nil {
		return nil
	}
	return n.ChildByFieldName(name, b.tl)
}

func (b *builder) fieldAny(n *ts.Node, names ...string) *ts.Node {
	for _, nm := range names {
		if c := b.field(n, nm); c != nil {
			return c
		}
	}
	return nil
}

func (b *builder) text(n *ts.Node) string { return n.Text(b.src) }

func (b *builder) link(in []pend, to int) {
	for _, p := range in {
		b.nodes[p.from].Succ = append(b.nodes[p.from].Succ, Edge{To: to, Label: p.label})
	}
}

// add makes a node placed at span, reading uses (and the definitions inside
// them) from uses and plain definitions from targets, and links in to it.
func (b *builder) add(kind NodeKind, span *ts.Node, text string, in []pend, uses, targets []*ts.Node) int {
	b.spend(8)
	a := &acc{defAt: map[uint32]bool{}, seenDef: map[string]bool{}, seenUse: map[string]bool{}}
	for _, t := range targets {
		if t != nil {
			b.targetIdents(t, a)
		}
	}
	for _, u := range uses {
		if u != nil {
			b.scan(u, a)
		}
	}
	id := len(b.nodes)
	b.nodes = append(b.nodes, Node{
		Kind: kind, Line: int(span.StartPoint().Row) + 1, EndLine: int(span.EndPoint().Row) + 1,
		Text: text, Defs: a.defs, Uses: a.uses,
	})
	b.link(in, id)
	return id
}

func (b *builder) simple(n *ts.Node, in []pend) int {
	return b.add(KindStmt, n, firstLine(b.text(n)), in, []*ts.Node{n}, nil)
}

// acc gathers one node's definitions and uses.
type acc struct {
	defs, uses       []string
	defAt            map[uint32]bool
	seenDef, seenUse map[string]bool
}

func (a *acc) def(name string, at uint32) {
	a.defAt[at] = true
	if name != "" && !a.seenDef[name] {
		a.seenDef[name] = true
		a.defs = append(a.defs, name)
	}
}

func (a *acc) use(name string) {
	if name != "" && !a.seenUse[name] {
		a.seenUse[name] = true
		a.uses = append(a.uses, name)
	}
}

// destructure are the node types a target list or pattern is made of.
var destructure = set("expression_list", "pattern_list", "tuple_pattern", "list_pattern", "list_splat_pattern",
	"array_pattern", "object_pattern", "pair_pattern", "assignment_pattern", "rest_pattern",
	"parenthesized_expression", "tuple", "list")

// targetIdents records the variables an assignment target names. A field
// or index target (a.b, a[i]) defines no local variable.
func (b *builder) targetIdents(n *ts.Node, a *acc) {
	if !b.spend(1) {
		return
	}
	t := b.typ(n)
	switch {
	case b.sp.idents[t]:
		a.def(b.text(n), n.StartByte())
	case destructure[t]:
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c == nil || !c.IsNamed() {
				continue
			}
			f := n.FieldNameForChild(i, b.tl)
			if f == "key" || f == "value" && t == "assignment_pattern" {
				continue
			}
			if f == "right" && t == "assignment_pattern" {
				continue
			}
			b.targetIdents(c, a)
		}
	}
}

// scan reads n for uses, and for the definitions of the assignments in it.
// Nested functions and classes are not entered.
func (b *builder) scan(n *ts.Node, a *acc) {
	if !b.spend(1) {
		return
	}
	t := b.typ(n)
	if b.sp.opaque[t] {
		return
	}
	if r, ok := b.sp.defs[t]; ok {
		var target *ts.Node
		switch {
		case r.self:
			target = n
		case r.field != "":
			target = b.field(n, r.field)
		case n.NamedChildCount() > 0:
			target = n.NamedChild(0)
		}
		if target != nil {
			before := len(a.defs)
			b.targetIdents(target, a)
			if r.aug {
				for _, d := range a.defs[before:] {
					a.use(d)
				}
			}
			if r.self {
				return
			}
		}
	}
	if b.sp.idents[t] {
		if !a.defAt[n.StartByte()] {
			a.use(b.text(n))
		}
		return
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		f := n.FieldNameForChild(i, b.tl)
		if b.sp.notUse[[2]string{t, f}] || b.sp.notUse[[2]string{t, "*"}] {
			continue
		}
		b.scan(c, a)
	}
}

// params returns the names a function's parameters (and Go receiver) bind.
func (b *builder) params(n *ts.Node) []string {
	a := &acc{defAt: map[uint32]bool{}, seenDef: map[string]bool{}, seenUse: map[string]bool{}}
	var walk func(p *ts.Node)
	walk = func(p *ts.Node) {
		if !b.spend(1) {
			return
		}
		t := b.typ(p)
		if b.sp.idents[t] {
			a.def(b.text(p), p.StartByte())
			return
		}
		if b.sp.opaque[t] || strings.HasSuffix(t, "type") || strings.HasSuffix(t, "_annotation") {
			return
		}
		for i := 0; i < p.ChildCount(); i++ {
			c := p.Child(i)
			if c == nil || !c.IsNamed() || paramSkipFields[p.FieldNameForChild(i, b.tl)] {
				continue
			}
			walk(c)
		}
	}
	for _, f := range []string{"receiver", "parameters", "parameter"} {
		if p := b.field(n, f); p != nil {
			walk(p)
		}
	}
	return a.defs
}

// seq builds a block's statements in order, or n alone when it is one
// statement, and returns the edges leaving the end.
func (b *builder) seq(n *ts.Node, in []pend) []pend {
	if n == nil || b.over {
		return in
	}
	if !b.sp.blocks[b.typ(n)] {
		return b.stmt(n, in)
	}
	for _, c := range namedChildren(n) {
		if b.over {
			break
		}
		in = b.stmt(c, in)
	}
	return in
}

func (b *builder) innermost(loop bool) *ctl {
	for i := len(b.ctls) - 1; i >= 0; i-- {
		if !loop || b.ctls[i].loop {
			return b.ctls[i]
		}
	}
	return nil
}

func (b *builder) stmt(n *ts.Node, in []pend) []pend {
	if !b.spend(1) {
		return nil
	}
	t := b.typ(n)
	switch {
	case commentTypes[t]:
		return in
	case b.sp.blocks[t]:
		return b.seq(n, in)
	}
	switch t {
	case "labeled_statement":
		if k := n.NamedChildCount(); k > 0 {
			return b.stmt(n.NamedChild(k-1), in)
		}
	case "if_statement":
		return b.ifStmt(n, in)
	case "for_statement", "for_in_statement", "enhanced_for_statement", "while_statement":
		return b.loop(n, in)
	case "do_statement":
		return b.doLoop(n, in)
	case "expression_switch_statement", "type_switch_statement", "select_statement",
		"switch_statement", "switch_expression", "match_statement":
		return b.switchStmt(n, in)
	case "return_statement", "raise_statement", "throw_statement":
		b.link([]pend{{from: b.simple(n, in)}}, exitNode)
		return nil
	case "break_statement":
		id := b.simple(n, in)
		if c := b.innermost(false); c != nil {
			c.brk = append(c.brk, pend{from: id})
		}
		return nil
	case "continue_statement":
		id := b.simple(n, in)
		if c := b.innermost(true); c != nil {
			c.cont = append(c.cont, pend{from: id})
		}
		return nil
	case "try_statement", "try_with_resources_statement":
		return b.try(n, in)
	case "with_statement", "synchronized_statement":
		body := b.field(n, "body")
		var head []*ts.Node
		for _, c := range namedChildren(n) {
			if c != body && !sameNode(c, body) {
				head = append(head, c)
			}
		}
		h := b.add(KindStmt, n, firstLine(b.text(n)), in, head, nil)
		return b.seq(body, []pend{{from: h}})
	}
	return []pend{{from: b.simple(n, in)}}
}

func sameNode(a, c *ts.Node) bool {
	return a != nil && c != nil && a.StartByte() == c.StartByte() && a.EndByte() == c.EndByte()
}

func (b *builder) ifStmt(n *ts.Node, in []pend) []pend {
	if init := b.field(n, "initializer"); init != nil {
		in = []pend{{from: b.simple(init, in)}}
	}
	cond := b.field(n, "condition")
	span := cond
	if span == nil {
		span = n
	}
	c := b.add(KindCond, span, firstLine(b.text(n)), in, []*ts.Node{cond}, nil)
	conseq := b.field(n, "consequence")
	outs := b.seq(conseq, []pend{{from: c, label: "true"}})
	falseIn := []pend{{from: c, label: "false"}}
	for i := 0; i < n.ChildCount(); i++ {
		a := n.Child(i)
		if a == nil || !a.IsNamed() || sameNode(a, cond) || sameNode(a, conseq) {
			continue
		}
		at := b.typ(a)
		if n.FieldNameForChild(i, b.tl) != "alternative" && at != "elif_clause" && at != "else_clause" {
			continue
		}
		switch at {
		case "elif_clause":
			ec := b.field(a, "condition")
			e := b.add(KindCond, ec, firstLine(b.text(a)), falseIn, []*ts.Node{ec}, nil)
			outs = append(outs, b.seq(b.field(a, "consequence"), []pend{{from: e, label: "true"}})...)
			falseIn = []pend{{from: e, label: "false"}}
		case "else_clause":
			body := b.field(a, "body")
			if body == nil && a.NamedChildCount() > 0 {
				body = a.NamedChild(0)
			}
			outs = append(outs, b.seq(body, falseIn)...)
			falseIn = nil
		default:
			outs = append(outs, b.seq(a, falseIn)...)
			falseIn = nil
		}
	}
	return append(outs, falseIn...)
}

func (b *builder) loop(n *ts.Node, in []pend) []pend {
	body := b.field(n, "body")
	text := firstLine(b.text(n))
	var h int
	var update *ts.Node
	hasExit := true
	switch t := b.typ(n); {
	case t == "for_statement" && b.sp == goSpec:
		var clause *ts.Node
		for i := 0; i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil && !sameNode(c, body) {
				clause = c
				break
			}
		}
		switch {
		case clause == nil:
			h = b.add(KindCond, n, text, in, nil, nil)
			hasExit = false
		case b.typ(clause) == "for_clause":
			if init := b.field(clause, "initializer"); init != nil {
				in = []pend{{from: b.simple(init, in)}}
			}
			update = b.field(clause, "update")
			if cond := b.field(clause, "condition"); cond != nil {
				h = b.add(KindCond, cond, text, in, []*ts.Node{cond}, nil)
			} else {
				h = b.add(KindCond, clause, text, in, nil, nil)
				hasExit = false
			}
		case b.typ(clause) == "range_clause":
			h = b.add(KindCond, clause, text, in, []*ts.Node{b.field(clause, "right")}, []*ts.Node{b.field(clause, "left")})
		default:
			h = b.add(KindCond, clause, text, in, []*ts.Node{clause}, nil)
		}
	case t == "for_statement" && b.sp == pySpec, t == "for_in_statement":
		left := b.field(n, "left")
		span := left
		if span == nil {
			span = n
		}
		h = b.add(KindCond, span, text, in, []*ts.Node{b.field(n, "right")}, []*ts.Node{left})
	case t == "enhanced_for_statement":
		name := b.field(n, "name")
		span := name
		if span == nil {
			span = n
		}
		h = b.add(KindCond, span, text, in, []*ts.Node{b.field(n, "value")}, []*ts.Node{name})
	case t == "for_statement": // TypeScript, Java
		if init := b.fieldAny(n, "initializer", "init"); init != nil {
			in = []pend{{from: b.simple(init, in)}}
		}
		update = b.fieldAny(n, "increment", "update")
		cond := b.field(n, "condition")
		if cond != nil && b.typ(cond) != "empty_statement" {
			h = b.add(KindCond, cond, text, in, []*ts.Node{cond}, nil)
		} else {
			h = b.add(KindCond, n, text, in, nil, nil)
			hasExit = false
		}
	default: // while
		cond := b.field(n, "condition")
		span := cond
		if span == nil {
			span = n
		}
		h = b.add(KindCond, span, text, in, []*ts.Node{cond}, nil)
	}
	c := &ctl{loop: true}
	b.ctls = append(b.ctls, c)
	back := b.seq(body, []pend{{from: h, label: "true"}})
	b.ctls = b.ctls[:len(b.ctls)-1]
	back = append(back, c.cont...)
	if update != nil {
		back = []pend{{from: b.add(KindStmt, update, firstLine(b.text(update)), back, []*ts.Node{update}, nil)}}
	}
	b.link(back, h)
	var outs []pend
	if hasExit {
		outs = []pend{{from: h, label: "false"}}
	}
	if alt := b.field(n, "alternative"); alt != nil { // Python's loop else
		eb := b.field(alt, "body")
		if eb == nil {
			eb = alt
		}
		outs = b.seq(eb, outs)
	}
	return append(outs, c.brk...)
}

func (b *builder) doLoop(n *ts.Node, in []pend) []pend {
	start := len(b.nodes)
	c := &ctl{loop: true}
	b.ctls = append(b.ctls, c)
	outs := b.seq(b.field(n, "body"), in)
	b.ctls = b.ctls[:len(b.ctls)-1]
	cond := b.field(n, "condition")
	span := cond
	if span == nil {
		span = n
	}
	h := b.add(KindCond, span, "while "+firstLine(b.textOr(cond)), append(outs, c.cont...), []*ts.Node{cond}, nil)
	target := start
	if start == h {
		target = h
	}
	b.link([]pend{{from: h, label: "true"}}, target)
	return append([]pend{{from: h, label: "false"}}, c.brk...)
}

func (b *builder) textOr(n *ts.Node) string {
	if n == nil {
		return ""
	}
	return b.text(n)
}

var caseTypes = set("expression_case", "default_case", "type_case", "communication_case",
	"switch_case", "switch_default", "switch_block_statement_group", "switch_rule", "case_clause")

// caseLabelFields and caseLabelTypes mark the parts of a case that are its
// label, not its statements.
var (
	caseLabelFields = set("value", "type", "communication", "pattern", "guard")
	caseLabelTypes  = set("switch_label", "case_pattern", "if_clause")
)

func (b *builder) switchStmt(n *ts.Node, in []pend) []pend {
	if init := b.field(n, "initializer"); init != nil {
		in = []pend{{from: b.simple(init, in)}}
	}
	head := b.fieldAny(n, "value", "condition", "subject")
	span := head
	if span == nil {
		span = n
	}
	h := b.add(KindCond, span, firstLine(b.text(n)), in, []*ts.Node{head}, nil)

	var cases []*ts.Node
	for _, holder := range []*ts.Node{n, b.field(n, "body")} {
		if holder == nil {
			continue
		}
		for _, c := range namedChildren(holder) {
			if caseTypes[b.typ(c)] {
				cases = append(cases, c)
			}
		}
	}
	c := &ctl{}
	b.ctls = append(b.ctls, c)
	var outs, carry []pend
	hasDefault := false
	for _, cs := range cases {
		if b.over {
			break
		}
		label, stmts, isDefault := b.caseParts(cs)
		hasDefault = hasDefault || isDefault
		cur := append([]pend{{from: h, label: label}}, carry...)
		carry = nil
		var last string
		for _, s := range stmts {
			cur = b.stmt(s, cur)
			last = b.typ(s)
			if b.sp.blocks[last] && s.NamedChildCount() > 0 {
				last = b.typ(s.NamedChild(s.NamedChildCount() - 1))
			}
		}
		rule := b.typ(cs) == "switch_rule"
		if (b.sp.fallThrough && !rule) || last == "fallthrough_statement" {
			carry = cur
		} else {
			outs = append(outs, cur...)
		}
	}
	b.ctls = b.ctls[:len(b.ctls)-1]
	outs = append(outs, carry...)
	if !hasDefault {
		outs = append(outs, pend{from: h, label: "no case"})
	}
	return append(outs, c.brk...)
}

// caseParts splits one case into its label, its statements and whether it is
// the default.
func (b *builder) caseParts(cs *ts.Node) (string, []*ts.Node, bool) {
	t := b.typ(cs)
	var labels []string
	var stmts []*ts.Node
	for i := 0; i < cs.ChildCount(); i++ {
		c := cs.Child(i)
		if c == nil || !c.IsNamed() || commentTypes[b.typ(c)] {
			continue
		}
		f := cs.FieldNameForChild(i, b.tl)
		if caseLabelFields[f] || caseLabelTypes[b.typ(c)] {
			if b.typ(c) != "if_clause" && f != "guard" {
				labels = append(labels, firstLine(b.text(c)))
			}
			continue
		}
		stmts = append(stmts, c)
	}
	label := strings.Join(labels, ", ")
	isDefault := t == "default_case" || t == "switch_default" || label == "_" ||
		strings.HasPrefix(label, "default") || (t == "switch_block_statement_group" || t == "switch_rule") && strings.Contains(label, "default")
	switch {
	case isDefault:
		label = "default"
	case !strings.HasPrefix(label, "case"):
		label = "case " + label
	}
	return label, stmts, isDefault
}

func (b *builder) try(n *ts.Node, in []pend) []pend {
	if r := b.field(n, "resources"); r != nil {
		in = []pend{{from: b.add(KindStmt, r, firstLine(b.text(r)), in, []*ts.Node{r}, nil)}}
	}
	body := b.field(n, "body")
	bodyOuts := b.seq(body, in)
	// An exception may leave the body at its start or its end.
	handlerIn := append(append([]pend(nil), in...), bodyOuts...)
	normal := bodyOuts
	var handlerOuts []pend
	var finally *ts.Node
	for _, h := range namedChildren(n) {
		if sameNode(h, body) {
			continue
		}
		switch b.typ(h) {
		case "except_clause", "except_group_clause", "catch_clause":
			hb := b.field(h, "body")
			var head []*ts.Node
			for _, c := range namedChildren(h) {
				if !sameNode(c, hb) && b.typ(c) != "block" {
					head = append(head, c)
				} else if hb == nil {
					hb = c
				}
			}
			hid := b.add(KindStmt, h, firstLine(b.text(h)), handlerIn, head, []*ts.Node{b.field(h, "parameter")})
			handlerOuts = append(handlerOuts, b.seq(hb, []pend{{from: hid}})...)
		case "else_clause":
			eb := b.field(h, "body")
			if eb == nil {
				eb = h
			}
			normal = b.seq(eb, normal)
		case "finally_clause":
			finally = b.field(h, "body")
			if finally == nil && h.NamedChildCount() > 0 {
				finally = h.NamedChild(h.NamedChildCount() - 1)
			}
		}
	}
	outs := append(normal, handlerOuts...)
	if finally != nil {
		outs = b.seq(finally, outs)
	}
	return outs
}

// namedChildren lists n's named children in order, in one pass. A loop of
// NamedChild(i) up to NamedChildCount() costs time quadratic in the number of
// children, since each call counts from the first child again: on a generated
// switch of 10,000 cases that was most of the analysis, and none of it
// counts against the work budget.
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
