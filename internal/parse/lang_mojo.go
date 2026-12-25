package parse

import (
	"github.com/sutrakam/graphlume/pkg/model"
)

// Mojo. What the index holds, see fixtures/langs/mojo/expected.tsv.
//
// The inferred query reads `fn` and `def`, and calls. This adds:
//
//   - a struct as a class and a trait as an interface, with the functions in them
//     as methods;
//   - `alias X = ...` and `comptime X = ...` at the top of the file, or in a struct
//     or a trait, as constants. The grammar does not know `alias`: it reads the
//     keyword as the name assigned to and the name as an error beside it.
//
// Not definitions: a struct's fields, a `var`, an alias inside a function.
func init() {
	const alias = `(expression_statement (assignment . (identifier) @_kw . (ERROR . (identifier) @name) (#eq? @_kw "alias")) @definition.constant)`
	const comptime = `(comptime_declaration . "comptime" . (identifier) @name) @definition.constant`
	const method = `(function_definition (identifier) @name) @definition.method`
	registerDefinitions("mojo", `
(struct_definition "struct" . (identifier) @name) @definition.class
(trait_definition "trait" . (identifier) @name) @definition.interface

(struct_definition `+method+`)
(struct_definition (decorated_definition `+method+`))
(trait_definition `+method+`)
(trait_definition (decorated_definition `+method+`))

(module `+alias+`)
(struct_definition `+alias+`)
(trait_definition `+alias+`)
(module `+comptime+`)
(struct_definition `+comptime+`)
(trait_definition `+comptime+`)
`, false)
	definitionRefiners["mojo"] = ownersBy(map[string]string{
		"struct_definition": "identifier", "trait_definition": "identifier",
	}, model.KindClass, model.KindInterface, model.KindFunction)
}
