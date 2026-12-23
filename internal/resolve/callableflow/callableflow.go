// Package callableflow follows named functions used as values inside one file
// to the calls made through them.
//
// A function handed to a parameter, assigned to a variable or stored in a
// field is later called through that parameter, variable or field. The call
// site names the parameter, not the function, so the name-based resolver
// cannot bind it. This package reads one JavaScript, TypeScript, Python or Go
// file, records where each named function's value goes, and reports, for each
// call made through a parameter, variable or field, the functions that may
// reach it.
//
// The analysis is flow-insensitive: the order of statements is ignored and a
// location holds every function ever put into it. Fields are keyed by name
// alone, whatever object holds them. Only functions defined in the same file
// are followed. Because of all three the result is never better than medium
// confidence.
//
// Two limits keep it finite and keep it honest. A location that could hold
// more than MaxTargets functions holds none, and so does every location it
// flows into: an arbitrary subset would be a partial answer presented as a
// whole one. A file whose parse or propagation runs past its work budget gives
// no sites at all (ErrBudget).
package callableflow

import (
	"context"
	"errors"
	"sort"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/sutrakam/graphlume/internal/grammarset"
)

// MaxTargets is the most functions one location may hold. A location past it
// reports none.
const MaxTargets = 32

// DefaultBudget is the work a file may cost: one unit per syntax node visited
// and one per function added to a location while propagating.
const DefaultBudget = 2_000_000

// MaxSourceBytes is the largest file analysed; a larger one is over budget.
// The analysis parses the file a second time, and on Go's net/http sources
// that parse costs about as much as the indexing parse did, so the cap and
// the parser's own step limits keep its worst case per file small.
const MaxSourceBytes = 256 << 10

// parseCeilingMicros is the wall-clock safety net of one file's parse, the
// indexing parse's own (parse.DefaultParseCeiling); a parse stopped by it is
// over budget. It is never the working limit: what a file gives must not
// depend on how busy the machine is. At half a second, a 110 KB file that
// parses in 0.1 s lost its sites on a loaded machine, and two indexes of the
// same tree disagreed.
const parseCeilingMicros = 60_000_000

// ErrBudget means the file was too large or too costly to analyse; no site is
// reported for it.
var ErrBudget = errors.New("callableflow: work budget exceeded")

// Site is one call made through a parameter, variable or field, and one named
// function of the same file that may reach it.
type Site struct {
	// Line and Col are 1-based and place the name the call is made through.
	Line int
	Col  int

	// Target is the function's name and TargetLine the 1-based line its
	// definition starts on.
	Target     string
	TargetLine int
}

// Supported reports whether lang is a language the analysis reads.
func Supported(lang string) bool {
	_, ok := grammarOf[lang]
	return ok
}

var grammarOf = map[string]string{
	"javascript": "javascript",
	"jsx":        "javascript",
	"typescript": "typescript",
	"tsx":        "tsx",
	"python":     "python",
	"go":         "go",
}

var (
	langMu    sync.Mutex
	langCache = map[string]*ts.Language{}
)

func loadLanguage(grammar string) (*ts.Language, error) {
	langMu.Lock()
	defer langMu.Unlock()
	if l, ok := langCache[grammar]; ok {
		return l, nil
	}
	l, err := grammars.LoadLanguage(grammar, grammarset.BlobByName(grammar))
	if err != nil {
		return nil, err
	}
	// The first parse in a grammar builds the parser's tables, which can take
	// longer than the parse of a whole file. Doing it here, unbounded, keeps
	// that one-off cost off the clock of whichever file happens to come first.
	if t, err := ts.NewParser(l).Parse(nil); err == nil && t != nil {
		t.Release()
	}
	langCache[grammar] = l
	return l, nil
}

// Analyze returns the sites of one file under DefaultBudget. A language it
// does not read gives nil and no error.
func Analyze(ctx context.Context, lang string, src []byte) ([]Site, error) {
	return AnalyzeBudget(ctx, lang, src, DefaultBudget)
}

// AnalyzeBudget is Analyze with an explicit work budget. Past the budget it
// returns nil and ErrBudget, never the sites found so far.
func AnalyzeBudget(ctx context.Context, lang string, src []byte, budget int) ([]Site, error) {
	grammar, ok := grammarOf[lang]
	if !ok {
		return nil, nil
	}
	if len(src) > MaxSourceBytes {
		return nil, ErrBudget
	}
	if !mayPassFunctions(src) {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tl, err := loadLanguage(grammar)
	if err != nil {
		return nil, err
	}
	ps := ts.NewParser(tl)
	ps.SetTimeoutMicros(parseCeilingMicros)
	tree, err := ps.Parse(src)
	if err != nil {
		return nil, err
	}
	defer tree.Release()
	if tree.ParseStoppedEarly() {
		return nil, ErrBudget
	}
	a := &analysis{lang: lang, tl: tl, src: src, budget: budget, nameHint: map[uint32]string{}}
	a.scopes = append(a.scopes, scope{parent: -1, declared: map[string]bool{}})
	if !a.walk(tree.RootNode(), 0) {
		return nil, ErrBudget
	}
	sites, ok := a.solve(ctx)
	if !ok {
		return nil, ErrBudget
	}
	return sites, nil
}

// scope is a function body, or the file itself at index 0.
type scope struct {
	parent   int
	name     string // "" for an anonymous function and for the file
	method   bool
	params   []string // "" for a parameter with no plain name
	line     int
	declared map[string]bool
}

// assign writes rhs to a variable (lhsVar, resolved once every scope's
// declarations are known) or to a field (lhs, already a location key).
type assign struct {
	scope  int
	lhsVar string
	lhs    string
	rhs    *ts.Node
}

type arg struct {
	keyword string
	value   *ts.Node
}

type call struct {
	scope  int
	callee *ts.Node
	args   []arg
}

type analysis struct {
	lang     string
	tl       *ts.Language
	src      []byte
	budget   int
	work     int
	scopes   []scope
	assigns  []assign
	calls    []call
	nameHint map[uint32]string // function node start byte -> declared name
	defs     map[string][]int  // function name -> scope indexes
	written  map[string]bool   // locations some assignment writes
}

func (a *analysis) spend(n int) bool {
	a.work += n
	return a.work <= a.budget
}

func (a *analysis) typ(n *ts.Node) string { return n.Type(a.tl) }

func (a *analysis) text(n *ts.Node) string { return n.Text(a.src) }

func (a *analysis) field(n *ts.Node, name string) *ts.Node {
	return n.ChildByFieldName(name, a.tl)
}

func varKey(s int, name string) string { return "v:" + itoa(s) + ":" + name }

func fieldKey(name string) string { return "f:" + name }

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}

// solve resolves the recorded assignments and calls into locations, propagates
// function values between them, and reads off the sites.
func (a *analysis) solve(ctx context.Context) ([]Site, bool) {
	a.defs = map[string][]int{}
	for i, s := range a.scopes {
		if i > 0 && s.name != "" {
			a.defs[s.name] = append(a.defs[s.name], i)
		}
	}

	a.written = map[string]bool{}
	for i := range a.assigns {
		as := &a.assigns[i]
		if as.lhsVar != "" {
			as.lhs = a.writeTarget(as.scope, as.lhsVar)
		}
		a.written[as.lhs] = true
	}

	pts := map[string]map[int]bool{}
	over := map[string]bool{}
	succ := map[string][]string{}
	var work []string

	add := func(loc string, d int) {
		if over[loc] {
			return
		}
		set := pts[loc]
		if set == nil {
			set = map[int]bool{}
			pts[loc] = set
		}
		if !set[d] {
			set[d] = true
			work = append(work, loc)
		}
	}
	flow := func(sc int, lhs string, rhs *ts.Node) {
		def, loc := a.value(sc, rhs)
		switch {
		case def > 0:
			add(lhs, def)
		case loc != "" && loc != lhs:
			succ[loc] = append(succ[loc], lhs)
		}
	}

	for _, as := range a.assigns {
		flow(as.scope, as.lhs, as.rhs)
	}
	type indirect struct {
		loc       string
		line, col int
	}
	var through []indirect
	for _, c := range a.calls {
		def, loc, offset := a.callee(c.scope, c.callee)
		if loc != "" {
			p := a.nameNode(c.callee)
			through = append(through, indirect{loc, int(p.StartPoint().Row) + 1, int(p.StartPoint().Column) + 1})
			continue
		}
		if def <= 0 {
			continue
		}
		params := a.scopes[def].params
		pos := 0
		for _, ar := range c.args {
			var name string
			if ar.keyword != "" {
				name = ar.keyword
				if !contains(params, name) {
					continue
				}
			} else {
				i := pos + offset
				pos++
				if i >= len(params) {
					continue
				}
				name = params[i]
			}
			if name == "" {
				continue
			}
			flow(c.scope, varKey(def, name), ar.value)
		}
	}

	for len(work) > 0 {
		if ctx.Err() != nil {
			return nil, false
		}
		loc := work[len(work)-1]
		work = work[:len(work)-1]
		if len(pts[loc]) > MaxTargets {
			over[loc] = true
			delete(pts, loc)
		}
		for _, to := range succ[loc] {
			if !a.spend(1) {
				return nil, false
			}
			if over[loc] {
				if !over[to] {
					over[to] = true
					delete(pts, to)
					work = append(work, to)
				}
				continue
			}
			for d := range pts[loc] {
				if !a.spend(1) {
					return nil, false
				}
				add(to, d)
			}
		}
	}

	type key struct {
		line, col, def int
	}
	seen := map[key]bool{}
	var out []Site
	for _, t := range through {
		if over[t.loc] {
			continue
		}
		for d := range pts[t.loc] {
			k := key{t.line, t.col, d}
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, Site{Line: t.line, Col: t.col, Target: a.scopes[d].name, TargetLine: a.scopes[d].line})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		if out[i].Col != out[j].Col {
			return out[i].Col < out[j].Col
		}
		return out[i].TargetLine < out[j].TargetLine
	})
	return out, true
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// value is what an expression evaluates to: a named function (its scope
// index, > 0), a location (its key), or neither.
func (a *analysis) value(sc int, n *ts.Node) (int, string) {
	for n != nil && a.typ(n) == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	if n == nil {
		return 0, ""
	}
	switch t := a.typ(n); {
	case t == "identifier" || t == "shorthand_property_identifier":
		return a.ident(sc, a.text(n))
	case a.isMember(t):
		if p := a.property(n); p != nil {
			return 0, fieldKey(a.text(p))
		}
	}
	return 0, ""
}

// callee is what a call is made on: a named function the call passes its
// arguments to (with the number of leading parameters the call does not
// fill), or a location the call is made through.
func (a *analysis) callee(sc int, n *ts.Node) (def int, loc string, offset int) {
	for n != nil && a.typ(n) == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	if n == nil {
		return 0, "", 0
	}
	t := a.typ(n)
	if t == "identifier" {
		def, loc = a.ident(sc, a.text(n))
		return def, loc, 0
	}
	if !a.isMember(t) {
		return 0, "", 0
	}
	p := a.property(n)
	if p == nil {
		return 0, "", 0
	}
	name := a.text(p)
	if loc := fieldKey(name); a.stored(loc) {
		return 0, loc, 0
	}
	if ds := a.defs[name]; len(ds) == 1 {
		d := ds[0]
		if a.lang == "python" && a.scopes[d].method {
			return d, "", 1
		}
		return d, "", 0
	}
	return 0, "", 0
}

// writeTarget is the variable an assignment to name in scope sc writes: the
// nearest scope declaring it, else the file's.
func (a *analysis) writeTarget(sc int, name string) string {
	for s := sc; s > 0; s = a.scopes[s].parent {
		if a.scopes[s].declared[name] {
			return varKey(s, name)
		}
	}
	return varKey(0, name)
}

// stored reports whether any assignment writes the location.
func (a *analysis) stored(loc string) bool { return a.written[loc] }

// ident resolves a bare name in a scope: a variable of the scope or one
// enclosing it, else a module-level variable that is not also a function's
// name, else the one non-method function of that name, else a module-level
// variable.
func (a *analysis) ident(sc int, name string) (int, string) {
	for s := sc; s > 0; s = a.scopes[s].parent {
		if a.scopes[s].declared[name] {
			return 0, varKey(s, name)
		}
	}
	var fn []int
	for _, d := range a.defs[name] {
		if !a.scopes[d].method {
			fn = append(fn, d)
		}
	}
	module := a.scopes[0].declared[name]
	if module && len(a.defs[name]) == 0 {
		return 0, varKey(0, name)
	}
	if len(fn) == 1 {
		return fn[0], ""
	}
	if module {
		return 0, varKey(0, name)
	}
	return 0, ""
}

func (a *analysis) isMember(t string) bool {
	return t == "member_expression" || t == "attribute" || t == "selector_expression"
}

func (a *analysis) property(n *ts.Node) *ts.Node {
	for _, f := range []string{"property", "attribute", "field"} {
		if p := a.field(n, f); p != nil {
			return p
		}
	}
	return nil
}

// nameNode is the node a call through n is placed at: the property of a
// member expression, else n itself.
func (a *analysis) nameNode(n *ts.Node) *ts.Node {
	for a.typ(n) == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	if a.isMember(a.typ(n)) {
		if p := a.property(n); p != nil {
			return p
		}
	}
	return n
}
