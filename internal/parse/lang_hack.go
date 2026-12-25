package parse

import (
	"github.com/sutrakam/graphlume/pkg/model"
)

// Hack. What the index holds, see fixtures/langs/hack/expected.tsv.
//
// The inferred query reads functions, methods, classes, interfaces and enums. This
// adds a trait (an interface), an enum class (a class), `type` and `newtype` (a
// type_alias), a type constant of a class likewise, a `const` and an enum's member
// (constants). A member is qualified by the type around it.
//
// Not definitions: properties, promoted constructor parameters, type parameters.
func init() {
	registerDefinitions("hack", `
(trait_declaration "trait" . (identifier) @name) @definition.trait
(enum_class_declaration (identifier) @name) @definition.class
(alias_declaration ["type" "newtype"] . (identifier) @name) @definition.type_alias
(type_const_declaration (identifier) @name) @definition.type_alias
(const_declarator . (identifier) @name) @definition.constant
(enumerator . (identifier) @name) @definition.constant
`, false)
	definitionRefiners["hack"] = ownersBy(map[string]string{
		"class_declaration": "identifier", "interface_declaration": "identifier", "trait_declaration": "identifier",
		"enum_declaration": "identifier", "enum_class_declaration": "identifier",
	}, model.KindClass, model.KindInterface, model.KindFunction, model.KindMethod)
}
