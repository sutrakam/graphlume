package parse

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	ts "github.com/odvcencio/gotreesitter"
)

// # pytest fixtures: the parameters that are uses, and the definitions they use
//
// A test function asks pytest for a fixture by declaring a parameter of its
// name; nothing calls it, so the tags query has no reference to report. This
// reads the two facts the resolver needs (internal/resolve/infer/pytestfixture.go):
//
//   - a function decorated `@pytest.fixture`, `@fixture` or
//     `@pytest_asyncio.fixture`, with or without arguments, is a fixture, and its
//     symbol carries model.SymbolFlagFixture;
//   - each parameter of a function named `test*` or of a fixture is a use of the
//     fixture of that name, written as a reference of kind reference.fixture at
//     the parameter. A fixture may itself ask for others.
//
// A parameter is not a use when pytest would not supply it: `self` and `cls`, one
// with a default, a starred one, or a name an `@pytest.mark.parametrize` on the
// function provides. Names are read from its first string argument only; a
// list of names or a keyword form is left as a use, and the resolver binds it
// only if a fixture of that name is in scope.

const fixtureRefKind = "reference.fixture"

type fixtureFacts struct {
	// defs holds the start byte of the name of each fixture definition.
	defs map[uint32]int
	refs []Reference
}

// pytestFacts reads a Python tree. Nil when the file has neither a fixture nor
// a test function that asks for one.
func (p *genericParser) pytestFacts(tree *ts.Tree, src []byte) (out *fixtureFacts) {
	if p.entry.Name != "python" || tree == nil {
		return nil
	}
	defer func() {
		// An untrusted tree, contained as every other reading of it is.
		if recover() != nil {
			RecoveredPanics.Add(1)
			out = nil
		}
	}()
	w := &fixtureWalker{lang: p.lang, src: src}
	w.visit(tree.RootNode(), 0)
	if len(w.facts.defs) == 0 && len(w.facts.refs) == 0 {
		return nil
	}
	return &w.facts
}

type fixtureWalker struct {
	lang  *ts.Language
	src   []byte
	facts fixtureFacts
}

func (w *fixtureWalker) visit(n *ts.Node, depth int) {
	if n == nil || depth > 200 {
		return
	}
	if n.Type(w.lang) == "function_definition" {
		w.function(n)
	}
	for i := 0; i < n.ChildCount(); i++ {
		w.visit(n.Child(i), depth+1)
	}
}

func (w *fixtureWalker) function(fn *ts.Node) {
	name := fn.ChildByFieldName("name", w.lang)
	params := fn.ChildByFieldName("parameters", w.lang)
	if name == nil || params == nil {
		return
	}
	fixture, provided := false, map[string]bool{}
	if deco := fn.Parent(); deco != nil && deco.Type(w.lang) == "decorated_definition" {
		for i := 0; i < deco.ChildCount(); i++ {
			c := deco.Child(i)
			if c == nil || c.Type(w.lang) != "decorator" {
				continue
			}
			text := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c.Text(w.src)), "@"))
			head, args, _ := strings.Cut(text, "(")
			head = strings.TrimSpace(head)
			switch {
			case head == "fixture" || strings.HasSuffix(head, ".fixture"):
				fixture = true
			case strings.HasSuffix(head, "parametrize"):
				for _, n := range strings.Split(firstString(args), ",") {
					provided[strings.TrimSpace(n)] = true
				}
			}
		}
	}
	if fixture {
		if w.facts.defs == nil {
			w.facts.defs = map[uint32]int{}
		}
		w.facts.defs[name.StartByte()] |= model.SymbolFlagFixture
	}
	if !fixture && !strings.HasPrefix(w.text(name), "test") {
		return
	}
	for i := 0; i < params.NamedChildCount(); i++ {
		id := w.paramName(params.NamedChild(i))
		if id == nil {
			continue
		}
		s := w.text(id)
		if s == "self" || s == "cls" || provided[s] {
			continue
		}
		start, end := id.StartPoint(), id.EndPoint()
		w.facts.refs = append(w.facts.refs, Reference{
			Name: s, Kind: fixtureRefKind, ReceiverKind: model.ReceiverBare,
			Range: model.Range{
				Start: model.Position{Line: int(start.Row) + 1, Col: int(start.Column)},
				End:   model.Position{Line: int(end.Row) + 1, Col: int(end.Column)},
			},
		})
	}
}

func (w *fixtureWalker) text(n *ts.Node) string { return n.Text(w.src) }

// paramName is the identifier of a parameter pytest supplies by name: a bare or
// annotated one. A parameter with a default or a star has none.
func (w *fixtureWalker) paramName(p *ts.Node) *ts.Node {
	if p == nil {
		return nil
	}
	switch p.Type(w.lang) {
	case "identifier":
		return p
	case "typed_parameter":
		if c := p.NamedChild(0); c != nil && c.Type(w.lang) == "identifier" {
			return c
		}
	}
	return nil
}

// firstString is the contents of the first string literal in s, "" when none.
func firstString(s string) string {
	i := strings.IndexAny(s, `"'`)
	if i < 0 {
		return ""
	}
	j := strings.IndexByte(s[i+1:], s[i])
	if j < 0 {
		return ""
	}
	return s[i+1 : i+1+j]
}
