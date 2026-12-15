package callableflow

import (
	"context"

	ts "github.com/odvcencio/gotreesitter"
)

// # Functions a function returns
//
// `function defineStore(id) { function useStore() {...}; return useStore }`
// hands its caller a function it declares, and the caller calls it through a
// local: `const use = defineStore('a'); use()`. The call names the local, so
// the name-based resolver cannot bind it; what binds it is the producing call
// (defineStore, which the resolver binds like any call) and the fact read
// here, from the producer's own file: which of its nested functions it returns.
//
// A function counts only when every return statement of its own body (not of
// a function nested in it) returns the same plain name, that name is declared
// directly in the body as a function (a function declaration, or a const, let
// or var whose value is a function expression or an arrow function: what the
// index holds as a function symbol), and nothing in the body assigns to the
// name. Anything else — a function that returns an object, a call, one of two
// names, or a name it reassigns — returns nothing this reads.

// Returned is one function's returned nested function.
type Returned struct {
	// Def is the returning function's name and DefLine the 1-based line its
	// definition starts on: the first overload signature, when TypeScript
	// declares some before the implementation, as the index folds them.
	Def     string
	DefLine int

	// Name is the nested function returned and Line the 1-based line its
	// definition starts on.
	Name string
	Line int
}

// ReturnedFunctions reads one JavaScript or TypeScript file under
// DefaultBudget. Any other language gives nil and no error.
func ReturnedFunctions(ctx context.Context, lang string, src []byte) ([]Returned, error) {
	grammar, ok := grammarOf[lang]
	if !ok || lang == "python" || lang == "go" {
		return nil, nil
	}
	if len(src) > MaxSourceBytes {
		return nil, ErrBudget
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tl, err := loadLanguage(grammar)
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
		return nil, ErrBudget
	}
	a := &analysis{lang: lang, tl: tl, src: src, budget: DefaultBudget}
	var out []Returned
	if !a.returnedIn(tree.RootNode(), &out) {
		return nil, ErrBudget
	}
	return out, nil
}

// returnedIn visits n and its descendants, appending each function that
// returns a nested function. It returns false once the budget is spent.
func (a *analysis) returnedIn(n *ts.Node, out *[]Returned) bool {
	if !a.spend(1) {
		return false
	}
	switch a.typ(n) {
	case "function_declaration", "generator_function_declaration":
		if nm := a.field(n, "name"); nm != nil {
			if r, ok := a.returnedBy(a.field(n, "body")); ok {
				r.Def, r.DefLine = a.text(nm), a.firstSignatureLine(n, a.text(nm))
				*out = append(*out, r)
			}
		}
	case "variable_declarator":
		nm, v := a.field(n, "name"), a.field(n, "value")
		if nm != nil && v != nil && a.typ(nm) == "identifier" && isFunctionValue(a.typ(v)) {
			if r, ok := a.returnedBy(a.field(v, "body")); ok {
				r.Def, r.DefLine = a.text(nm), int(n.StartPoint().Row)+1
				if p := n.Parent(); p != nil {
					r.DefLine = int(p.StartPoint().Row) + 1
				}
				*out = append(*out, r)
			}
		}
	}
	for _, c := range namedChildren(n) {
		if !a.returnedIn(c, out) {
			return false
		}
	}
	return true
}

func isFunctionValue(t string) bool {
	return t == "arrow_function" || t == "function_expression" || t == "function"
}

// firstSignatureLine is the line of the first of the overload signatures of
// name written directly before the implementation n, or n's own line.
func (a *analysis) firstSignatureLine(n *ts.Node, name string) int {
	at := n
	if p := n.Parent(); p != nil && a.typ(p) == "export_statement" {
		at = p
	}
	line := int(at.StartPoint().Row) + 1
	for s := at.PrevSibling(); s != nil; s = s.PrevSibling() {
		t := a.typ(s)
		if !s.IsNamed() || t == "comment" {
			continue
		}
		sig := s
		if t == "export_statement" {
			if d := a.field(s, "declaration"); d != nil {
				sig = d
			}
		}
		if a.typ(sig) != "function_signature" {
			break
		}
		if nm := a.field(sig, "name"); nm == nil || a.text(nm) != name {
			break
		}
		line = int(s.StartPoint().Row) + 1
	}
	return line
}

// returnedBy is the nested function a function body returns, without Def.
func (a *analysis) returnedBy(body *ts.Node) (Returned, bool) {
	if body == nil || a.typ(body) != "statement_block" {
		return Returned{}, false
	}
	declared := map[string]int{}
	for _, c := range namedChildren(body) {
		switch a.typ(c) {
		case "function_declaration", "generator_function_declaration":
			if nm := a.field(c, "name"); nm != nil {
				declared[a.text(nm)] = int(c.StartPoint().Row) + 1
			}
		case "lexical_declaration", "variable_declaration":
			for _, d := range namedChildren(c) {
				if a.typ(d) != "variable_declarator" {
					continue
				}
				nm, v := a.field(d, "name"), a.field(d, "value")
				if nm != nil && v != nil && a.typ(nm) == "identifier" && isFunctionValue(a.typ(v)) {
					declared[a.text(nm)] = int(c.StartPoint().Row) + 1
				}
			}
		}
	}
	if len(declared) == 0 {
		return Returned{}, false
	}
	name, ok := "", true
	assigned := map[string]bool{}
	var visit func(n *ts.Node)
	visit = func(n *ts.Node) {
		if !ok || !a.spend(1) {
			ok = false
			return
		}
		t := a.typ(n)
		if funcTypes[t] || t == "class_declaration" || t == "class" {
			return
		}
		switch t {
		case "return_statement":
			kids := namedChildren(n)
			if len(kids) != 1 || a.typ(kids[0]) != "identifier" {
				ok = false
				return
			}
			got := a.text(kids[0])
			if name != "" && name != got {
				ok = false
				return
			}
			name = got
		case "assignment_expression", "augmented_assignment_expression":
			if l := a.field(n, "left"); l != nil && a.typ(l) == "identifier" {
				assigned[a.text(l)] = true
			}
		}
		for _, c := range namedChildren(n) {
			visit(c)
		}
	}
	for _, c := range namedChildren(body) {
		visit(c)
	}
	line, isNested := declared[name]
	if !ok || name == "" || !isNested || assigned[name] {
		return Returned{}, false
	}
	return Returned{Name: name, Line: line}, true
}
