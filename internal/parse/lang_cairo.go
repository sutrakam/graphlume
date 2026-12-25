package parse

import (
	"bytes"
)

// Cairo. What the index holds, see fixtures/langs/cairo/expected.tsv.
//
//   - `mod` is a module, `struct` and `enum` are classes, `trait` an interface,
//     `type X = T;` a type_alias and `const X` a constant;
//   - an `impl` has a name of its own (`impl PointShape of Shape<Point>`) and is a
//     class: its functions are called through it (`PointShape::area`);
//   - `fn` is a method in a trait or an impl and a function anywhere else.
//
// Not definitions: struct fields, enum variants, `use`, locals.
//
// A definition is qualified by the modules, traits and impls around it
// (`Counter.CounterImpl.get`).
//
// The grammar does not know `pub`: one `pub` leaves the rest of the file unread.
// cairoWithoutPub overwrites it before the parse, and the signature still shows it.
func init() {
	registerDefinitions("cairo", cairoDefinitions, true)
	registerReadable("cairo", cairoWithoutPub)
	definitionRefiners["cairo"] = ownersBy(map[string]string{
		"mod_item": "identifier", "trait_item": "type_identifier", "impl_item": "type_identifier",
	})
}

const cairoDefinitions = `
(mod_item (identifier) @name) @definition.module
(const_item (identifier) @name) @definition.constant
(struct_item (type_identifier) @name) @definition.class
(enum_item (type_identifier) @name) @definition.class
(trait_item (type_identifier) @name) @definition.interface
(impl_item "impl" . (type_identifier) @name) @definition.class
(type_item "type" . (type_identifier) @name) @definition.type_alias

(function_definition (identifier) @name) @definition.function
(impl_item (block (function_definition (identifier) @name) @definition.method))
(trait_item (declaration_list (function_definition (identifier) @name) @definition.method))
(trait_item (declaration_list (function_signature (identifier) @name) @definition.method))

(call_expression (identifier) @name) @reference.call
`

// cairoWithoutPub overwrites `pub` and `pub(crate)` with spaces. `pub` is a
// reserved word, so wherever it stands as code it is the modifier.
func cairoWithoutPub(src []byte) []byte {
	if !bytes.Contains(src, []byte("pub")) {
		return src
	}
	out := bytes.Clone(src)
	cLikeCode(src, false, func(start, end int) {
		if string(src[start:end]) != "pub" {
			return
		}
		if end < len(src) && src[end] == '(' {
			// What stands in the brackets is `crate` or a short path.
			if i := bytes.IndexAny(src[end:min(end+100, len(src))], ")\n"); i > 0 && src[end+i] == ')' {
				end += i + 1
			}
		}
		blankKeepingLines(out[start:end])
	})
	return out
}
