package parse

import (
	"github.com/sutrakam/graphlume/pkg/model"
)

// Thrift. What the index holds, see fixtures/langs/thrift/expected.tsv.
//
//   - struct, union, exception, enum and senum are classes, a service an
//     interface, a typedef a type_alias, a const a constant and an enum's member
//     a constant;
//   - a service's function is a method, qualified by the service (`Calc.add`).
//
// `service Calc extends shared.Base` is an EXTENDS of Base: the name before the dot
// is the file that declares it. Not definitions: fields, parameters, namespaces.
func init() {
	registerDefinitions("thrift", `
(typedef_definition (typedef_identifier) @name) @definition.type_alias
(const_definition (type) . (identifier) @name) @definition.constant
(enum_definition "enum" . (identifier) @name) @definition.class
(enum_definition "{" (identifier) @name @definition.constant)
(senum_definition "senum" . (identifier) @name) @definition.class
(struct_definition "struct" . (identifier) @name) @definition.class
(union_definition "union" . (identifier) @name) @definition.class
(exception_definition "exception" . (identifier) @name) @definition.class
(service_definition "service" . (identifier) @name) @definition.interface
(function_definition (type) . (identifier) @name) @definition.method
(service_definition "extends" (identifier) @name @reference.extends . "{")
`, true)
	definitionRefiners["thrift"] = ownersBy(map[string]string{
		"service_definition": "identifier", "enum_definition": "identifier",
	}, model.KindInterface, model.KindClass)
}
