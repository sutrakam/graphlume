package parse

import (
	"github.com/sutrakam/graphlume/pkg/model"

	ts "github.com/odvcencio/gotreesitter"
)

// # Where an import is in scope
//
//	def g():
//	    from a import main as m
//	    return m()
//
//	def h():
//	    from b import main as m
//	    return m()
//
// An import written in a function, a block or a module's body binds its names
// there and nowhere else. A row that said only "this file imports main as m"
// left the resolver to choose one m for both functions, and it chose the first.
// Import.Scopes is the part of the file a row holds in, and is empty for an
// import that holds in the whole file.
//
// How far a statement reaches is the language's own rule:
//
//   - Python binds the name for the whole function, or class body, it is in;
//   - Rust brings a `use` into the whole block or module body it is in;
//   - Elixir, OCaml and Lua (a `local`) bind from the statement to the end of
//     the block that holds it;
//   - Fortran brings the names of a `use` into the program unit it is in, and
//     the procedures that unit contains;
//   - JavaScript binds a `require` as the declaration that holds it does: a
//     const or let in its block, a var in its function.
//
// A row of any other language holds in the whole file, as it always did.

// importScope returns the part of the file an import written at n holds in,
// or nil for the whole file.
func importScope(language string, lang *ts.Language, n *ts.Node) []model.Range {
	if n == nil {
		return nil
	}
	switch language {
	case "python":
		for child, p := n, n.Parent(); p != nil; child, p = p, p.Parent() {
			switch p.Type(lang) {
			case "function_definition", "class_definition":
				if body := p.ChildByFieldName("body", lang); body != nil && body.StartByte() == child.StartByte() {
					return []model.Range{nodeRange(body)}
				}
			}
		}
	case "rust":
		for p := n.Parent(); p != nil; p = p.Parent() {
			switch p.Type(lang) {
			case "block", "declaration_list":
				return []model.Range{nodeRange(p)}
			}
		}
	case "fortran":
		for p := n.Parent(); p != nil; p = p.Parent() {
			switch p.Type(lang) {
			case "module", "submodule", "program", "function", "subroutine", "module_procedure":
				return []model.Range{nodeRange(p)}
			}
		}
	case "elixir":
		return scopeFrom(n, lang, "do_block")
	case "ocaml":
		return scopeFrom(n, lang, "structure", "let_expression")
	case "lua":
		// Only a `local` is bound in its block. An assignment to a plain name
		// writes a global.
		local := false
		for p := n.Parent(); p != nil; p = p.Parent() {
			switch p.Type(lang) {
			case "variable_declaration":
				local = true
			case "block":
				if !local {
					return nil
				}
				return scopeFrom(n, lang, "block")
			case "string", "function_call", "arguments", "expression_list", "assignment_statement":
			default:
				return nil
			}
		}
	}
	return nil
}

// scopeFrom is the range from a statement to the end of the nearest node above
// it of one of the given types, or nil when there is none.
func scopeFrom(n *ts.Node, lang *ts.Language, types ...string) []model.Range {
	for p := n.Parent(); p != nil; p = p.Parent() {
		t := p.Type(lang)
		for _, want := range types {
			if t == want {
				r := nodeRange(p)
				r.Start = nodeRange(n).Start
				return []model.Range{r}
			}
		}
	}
	return nil
}

func nodeRange(n *ts.Node) model.Range {
	return model.Range{
		Start: model.Position{Line: int(n.StartPoint().Row) + 1, Col: int(n.StartPoint().Column)},
		End:   model.Position{Line: int(n.EndPoint().Row) + 1, Col: int(n.EndPoint().Column)},
	}
}

// joinScopes is where a name holds when two statements bind it: in both their
// scopes, or the whole file when either holds there.
func joinScopes(a, b []model.Range) []model.Range {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	out := append([]model.Range(nil), a...)
	for _, r := range b {
		dup := false
		for _, have := range out {
			dup = dup || have == r
		}
		if !dup {
			out = append(out, r)
		}
	}
	return out
}

func sameScopes(a, b []model.Range) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// mapScopes rewrites each scope's position, for a reader that moves every
// position of a result into another text's coordinates.
func mapScopes(in []model.Range, move func(model.Range) model.Range) []model.Range {
	if len(in) == 0 {
		return in
	}
	out := make([]model.Range, len(in))
	for i, r := range in {
		out[i] = move(r)
	}
	return out
}
