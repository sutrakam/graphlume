package parse

import (
	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// # A local taken from a required module's table
//
//	local test_env = require("spec.util.test_env")    Path "spec.util.test_env", Alias "test_env"
//	local P = test_env.P                               Path "spec.util.test_env", Alias ".P"
//	local run = test_env.run_luarocks                  Path "spec.util.test_env", Alias ".run=run_luarocks"
//
// A module hands its functions out through its table, local ones included
// (`local function P ... test_env.P = P`), and a spec takes them back into
// locals of their own. A bare `P(...)` then calls the module's P, which the
// file states nowhere else: the row is what lets the resolver bind it to that
// module rather than to whichever file declares a function of the name.
// Only declarations at the top of the file are read, for the reason given at
// the CommonJS rows: they bind the name for the whole file.
func (p *genericParser) luaFieldBindings(root *ts.Node, src []byte) (out []Import) {
	lang := p.lang
	required := map[string]string{}
	pairs := func(stmt *ts.Node) (names, values []*ts.Node) {
		if stmt == nil || stmt.Type(lang) != "variable_declaration" || stmt.NamedChildCount() != 1 {
			return nil, nil
		}
		a := stmt.NamedChild(0)
		if a == nil || a.Type(lang) != "assignment_statement" {
			return nil, nil
		}
		for i := 0; i < a.NamedChildCount(); i++ {
			c := a.NamedChild(i)
			switch c.Type(lang) {
			case "variable_list":
				for j := 0; j < c.NamedChildCount(); j++ {
					names = append(names, c.NamedChild(j))
				}
			case "expression_list":
				for j := 0; j < c.NamedChildCount(); j++ {
					values = append(values, c.NamedChild(j))
				}
			}
		}
		if len(names) != len(values) {
			return nil, nil
		}
		return names, values
	}
	requirePath := func(v *ts.Node) string {
		if v == nil || v.Type(lang) != "function_call" || v.NamedChildCount() != 2 {
			return ""
		}
		f, args := v.NamedChild(0), v.NamedChild(1)
		if f.Type(lang) != "identifier" || f.Text(src) != "require" || args.NamedChildCount() != 1 {
			return ""
		}
		s := args.NamedChild(0)
		if s == nil || s.Type(lang) != "string" {
			return ""
		}
		for i := 0; i < s.NamedChildCount(); i++ {
			if c := s.NamedChild(i); c.Type(lang) == "string_content" {
				return c.Text(src)
			}
		}
		return ""
	}
	for _, stmt := range root.Children() {
		names, values := pairs(stmt)
		for i, nm := range names {
			if nm.Type(lang) != "identifier" {
				continue
			}
			local := nm.Text(src)
			if path := requirePath(values[i]); path != "" {
				required[local] = path
				continue
			}
			v := values[i]
			if v.Type(lang) != "dot_index_expression" || v.NamedChildCount() != 2 {
				continue
			}
			table, field := v.NamedChild(0), v.NamedChild(1)
			if table.Type(lang) != "identifier" || field.Type(lang) != "identifier" {
				continue
			}
			path, ok := required[table.Text(src)]
			if !ok {
				continue
			}
			alias := memberAliasPrefix + local
			if exported := field.Text(src); exported != local {
				alias = renamedMember(local, exported)
			}
			out = append(out, Import{Path: path, Alias: alias, Range: model.Range{
				Start: model.Position{Line: int(stmt.StartPoint().Row) + 1, Col: int(stmt.StartPoint().Column)},
				End:   model.Position{Line: int(stmt.EndPoint().Row) + 1, Col: int(stmt.EndPoint().Column)},
			}})
		}
	}
	return out
}
