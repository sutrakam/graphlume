package parse

import (
	"path"
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// GraphQL. What the index holds, see fixtures/langs/graphql/expected.tsv:
//
//   - object types, input types, enums and unions are a class;
//   - interfaces are an interface;
//   - scalars are a type alias (a name for a leaf type);
//   - directive definitions are a function;
//   - named operations (query X, mutation X, subscription X) and fragments
//     are a function. An anonymous operation has no name and is skipped.
//
// Fields, arguments, enum values and input fields are not definitions. An
// `extend type X` adds to X and does not define it again, so extensions are
// not captured.
//
// The grammar puts a type's """description""" inside the type node, in front
// of the keyword, so the node starts on the description's line. A type
// without a description is captured as the whole node. For one with a
// description the name is captured instead, which puts the symbol on the line
// of the keyword and name but spans only the name: the grammar has no node for
// the declaration without its description.
//
// Cross-file types. A schema is one namespace across its files, and the
// language has no import statement; the loaders that split a schema over files
// state the link in a comment (`#import "./user.graphql"`), which is what
// graphqlImports reads. A type named by a field, an argument, an input field,
// a union member, an `implements` clause or an operation variable, or by a
// fragment's type condition, is a use of that type (`reference.type`), bound
// to the declaration of the files the comments reach, or of the file itself.
func init() {
	registerDefinitions("graphql", graphqlDefinitions, true)
	registerImportFix("graphql", graphqlImport)
}

// graphqlImportComment matches `# import "./a.graphql"` and the form that
// names what it takes, `# import User, Post from "./a.graphql"`.
var graphqlImportComment = relazy.New(`^\s*#\s*import\b[^"']*["']([^"']+)["']`)

// graphqlImports reads the file imports the comments of a schema state.
func (p *genericParser) graphqlImports(tree *ts.Tree, src []byte) (out []Import) {
	if tree == nil {
		return nil
	}
	for i, line := range strings.Split(string(src), "\n") {
		m := graphqlImportComment.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		at := model.Position{Line: i + 1, Col: 0}
		out = append(out, Import{Path: m[1], Range: model.Range{
			Start: at, End: model.Position{Line: i + 1, Col: len(line)},
		}})
	}
	return out
}

// graphqlImport rewrites an import path, relative to the importing file, to the
// repository path of the file it names, without the extension.
func graphqlImport(filePath string, imp Import) []Import {
	p := imp.Path
	if strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") {
		p = path.Join(path.Dir(filePath), p)
	}
	for _, ext := range []string{".graphql", ".graphqls", ".gql"} {
		p = strings.TrimSuffix(p, ext)
	}
	p = path.Clean(p)
	if p == "" || p == "." || strings.HasPrefix(p, "..") {
		return nil
	}
	imp.Path = p
	return []Import{imp}
}

const graphqlDefinitions = `
(object_type_definition . (name) @name) @definition.class
(object_type_definition (description) . (name) @name @definition.class)
(input_object_type_definition . (name) @name) @definition.class
(input_object_type_definition (description) . (name) @name @definition.class)
(enum_type_definition . (name) @name) @definition.class
(enum_type_definition (description) . (name) @name @definition.class)
(union_type_definition . (name) @name) @definition.class
(union_type_definition (description) . (name) @name @definition.class)
(interface_type_definition . (name) @name) @definition.interface
(interface_type_definition (description) . (name) @name @definition.interface)
(scalar_type_definition . (name) @name) @definition.type_alias
(scalar_type_definition (description) . (name) @name @definition.type_alias)
(directive_definition . (name) @name) @definition.function
(directive_definition (description) . (name) @name @definition.function)
(operation_definition (operation_type) . (name) @name) @definition.function
(fragment_definition (fragment_name (name) @name)) @definition.function
(named_type (name) @name) @reference.type
`
