// Package pdg builds a program dependence graph for each function of one
// file: an intra-procedural control-flow graph read from the parse tree,
// the control dependences over it (which branch of which condition decides
// whether a statement runs) and the reaching definitions of each local
// variable (which assignments a use may read).
//
// It reads Go, TypeScript and JavaScript, Python and Java. The graph is built
// per statement, not per expression: short-circuit operators and conditional
// expressions do not split a statement, a labelled break or continue is taken
// to name the innermost loop, an exception may leave a try body from its start
// or its end only, and fields, globals and calls are not definitions. Answers
// are therefore leads at medium confidence, never proofs.
//
// Each function has its own work budget. A function past it is marked
// skipped (pdg_skipped) and holds no graph: an analysis is whole or absent,
// never half built.
package pdg

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/sutrakam/graphlume/internal/grammarset"
)

// DefaultBudget is the work one function may cost: one unit per syntax node
// visited while building its graph, and eight per graph node.
const DefaultBudget = 60_000

// maxDataflowBits bounds the reaching-definitions sets: graph nodes times
// definitions. A function past it is skipped like one past the budget.
const maxDataflowBits = 16 << 20

// MaxSourceBytes is the largest file analysed; a larger one gives ErrTooLarge.
const MaxSourceBytes = 1 << 20

// parseTimeoutMicros bounds the parse of one file (times raceClockScale).
const parseTimeoutMicros = 2_000_000

// ErrTooLarge means the file was too large, or too slow to parse, to analyse.
var ErrTooLarge = errors.New("pdg: file too large to analyse")

// SkippedMark is how an answer names a function past its budget.
const SkippedMark = "pdg_skipped"

// Options tune one analysis.
type Options struct {
	// Budget is the per-function work budget; zero means DefaultBudget.
	Budget int
}

// NodeKind tells a graph node's role.
type NodeKind string

const (
	KindEntry NodeKind = "entry"
	KindExit  NodeKind = "exit"
	KindCond  NodeKind = "cond" // a branch: if, loop head, switch head
	KindStmt  NodeKind = "stmt"
)

// Node is one statement or condition of a function.
type Node struct {
	Kind    NodeKind
	Line    int // 1-based first line
	EndLine int
	Text    string   // the statement's first line, or the condition
	Defs    []string // local variables it assigns
	Uses    []string // identifiers it reads
	Succ    []Edge
}

// Edge is a control-flow edge; Label names the branch taken ("true",
// "false", "case 1", ...) and is empty for plain fall-through.
type Edge struct {
	To    int
	Label string
}

// Func is one function's graph. Nodes[0] is its entry, which defines the
// parameters, and Nodes[1] its exit.
type Func struct {
	Name    string
	Line    int
	EndLine int

	// Skipped is set when the function was past its budget; SkipReason says
	// why, and Nodes is empty.
	Skipped    bool
	SkipReason string

	Nodes []Node

	cdeps   [][]dep    // direct control dependences per node
	defs    []defSite  // every definition, indexed by bit
	reachIn [][]uint64 // definitions reaching each node's entry
}

type dep struct {
	cond  int
	label string
}

type defSite struct {
	node int
	v    string
}

// File is the analysis of one file.
type File struct {
	Lang  string
	Funcs []*Func
}

// Skipped counts the functions past their budget.
func (f *File) Skipped() int {
	n := 0
	for _, fn := range f.Funcs {
		if fn.Skipped {
			n++
		}
	}
	return n
}

// FuncAt returns the innermost function whose span holds line, or nil.
func (f *File) FuncAt(line int) *Func {
	var best *Func
	for _, fn := range f.Funcs {
		if line < fn.Line || line > fn.EndLine {
			continue
		}
		if best == nil || fn.EndLine-fn.Line < best.EndLine-best.Line {
			best = fn
		}
	}
	return best
}

// Supported reports whether lang is a language the analysis reads.
func Supported(lang string) bool {
	_, ok := specs[lang]
	return ok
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

// Analyze builds the graph of every function in src. A language it does not
// read gives nil and no error.
func Analyze(ctx context.Context, lang string, src []byte, opts Options) (*File, error) {
	sp, ok := specs[lang]
	if !ok {
		return nil, nil
	}
	if len(src) > MaxSourceBytes {
		return nil, ErrTooLarge
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tl, err := loadLanguage(sp.grammar)
	if err != nil {
		return nil, err
	}
	ps := ts.NewParser(tl)
	ps.SetTimeoutMicros(parseTimeoutMicros * raceClockScale)
	tree, err := ps.Parse(src)
	if err != nil {
		return nil, err
	}
	defer tree.Release()
	if tree.ParseStoppedEarly() {
		return nil, ErrTooLarge
	}
	budget := opts.Budget
	if budget <= 0 {
		budget = DefaultBudget
	}
	out := &File{Lang: lang}
	var visit func(n *ts.Node) error
	visit = func(n *ts.Node) error {
		t := n.Type(tl)
		if sp.funcs[t] {
			if fn := buildFunc(sp, tl, src, n, budget); fn != nil {
				out.Funcs = append(out.Funcs, fn)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		for _, c := range namedChildren(n) {
			if err := visit(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(tree.RootNode()); err != nil {
		return nil, err
	}
	sort.SliceStable(out.Funcs, func(i, j int) bool { return out.Funcs[i].Line < out.Funcs[j].Line })
	return out, nil
}

// Gate is a condition that decides whether a statement runs.
type Gate struct {
	Line   int
	Text   string
	Branch string // the branch the statement needs: "true", "false", "case 1", ...
	Depth  int    // 1 for the nearest condition, 2 for the one deciding it, ...
}

// Def is a definition of a variable.
type Def struct {
	Var  string
	Line int
	Text string
}

// nodesAt returns the statements on line: those whose span holds it, the
// narrowest first. The entry and exit are never among them.
func (f *Func) nodesAt(line int) []int {
	var out []int
	span := -1
	for i := 2; i < len(f.Nodes); i++ {
		n := f.Nodes[i]
		if line < n.Line || line > n.EndLine {
			continue
		}
		s := n.EndLine - n.Line
		switch {
		case span < 0 || s < span:
			out, span = []int{i}, s
		case s == span:
			out = append(out, i)
		}
	}
	return out
}

// Gates returns the conditions the statements on line are control dependent
// on, transitively: the nearest first, each once. A skipped function, and a
// line with no statement, give nil.
func (f *Func) Gates(line int) []Gate {
	if f == nil || f.Skipped {
		return nil
	}
	start := f.nodesAt(line)
	if len(start) == 0 {
		return nil
	}
	self := map[int]bool{}
	for _, n := range start {
		self[n] = true
	}
	seen := map[dep]bool{}
	var out []Gate
	frontier := start
	for depth := 1; len(frontier) > 0; depth++ {
		var next []int
		var level []Gate
		for _, n := range frontier {
			for _, d := range f.cdeps[n] {
				if d.cond == 0 || self[d.cond] || seen[d] {
					continue
				}
				seen[d] = true
				c := f.Nodes[d.cond]
				level = append(level, Gate{Line: c.Line, Text: c.Text, Branch: d.label, Depth: depth})
				next = append(next, d.cond)
			}
		}
		sort.SliceStable(level, func(i, j int) bool {
			if level[i].Line != level[j].Line {
				return level[i].Line > level[j].Line
			}
			return level[i].Branch < level[j].Branch
		})
		out = append(out, level...)
		for _, n := range next {
			self[n] = true
		}
		frontier = next
	}
	return out
}

// ReachingDefs returns the definitions that reach the statements on line and
// that they read: of v alone, or of every variable they use when v is empty.
// Sorted by variable, then line.
func (f *Func) ReachingDefs(line int, v string) []Def {
	if f == nil || f.Skipped {
		return nil
	}
	seen := map[int]bool{}
	var out []Def
	for _, n := range f.nodesAt(line) {
		uses := map[string]bool{}
		for _, u := range f.Nodes[n].Uses {
			if v == "" || u == v {
				uses[u] = true
			}
		}
		in := f.reachIn[n]
		for i, d := range f.defs {
			if in[i/64]&(1<<(uint(i)%64)) == 0 || !uses[d.v] || seen[i] {
				continue
			}
			seen[i] = true
			dn := f.Nodes[d.node]
			text := dn.Text
			if d.node == 0 {
				text = "parameter"
			}
			out = append(out, Def{Var: d.v, Line: dn.Line, Text: text})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Var != out[j].Var {
			return out[i].Var < out[j].Var
		}
		return out[i].Line < out[j].Line
	})
	return out
}

// firstLine is the first line of s, trimmed and cut to a readable length.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return s
}
