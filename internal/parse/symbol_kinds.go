package parse

// Declarations that had no symbol, or one of the catch-all kind, added to
// each language's supplement: enum members, C and C++ constants, enums, unions
// and macros, C# fields and delegates, and a Rust `mod name;`.
//
// An enum member is a constant in every language here, as it already is in
// Swift, Dart, Zig and Go. It is what a `switch` names and what "where is
// Level.High declared" asks for; before, C#, C, C++, Java, Rust and TypeScript
// had no symbol for one, and Kotlin, PHP and Scala listed it as a function,
// the catch-all kind for a pattern that names none.
func init() {
	add := func(language, patterns string) { supplements[language] += "\n" + patterns }

	// C#. A field is a field as a property is (lang_c_sharp.go), const and
	// static readonly included, the way Java lists a static final. A delegate
	// declares a type. A const declared in a method body is a local.
	add("c_sharp", `
(delegate_declaration (identifier) @name . [(parameter_list) (type_parameter_list)]) @definition.type
(enum_member_declaration name: (identifier) @name) @definition.constant
(field_declaration (variable_declaration (variable_declarator . (identifier) @name))) @definition.field
`)

	// Rust. `mod name;` declares the module whose body is another file; it is
	// where the name is brought into the crate, and what `name::f()` is
	// written against in this file.
	add("rust", `
(enum_variant name: (identifier) @name) @definition.constant
(mod_item name: (identifier) @name !body) @definition.module
`)

	add("java", `
(enum_constant name: (identifier) @name) @definition.constant
`)

	const tsEnumMembers = `
(enum_body (property_identifier) @name @definition.constant)
(enum_assignment name: (property_identifier) @name) @definition.constant
`
	add("typescript", tsEnumMembers)
	add("tsx", tsEnumMembers)

	add("kotlin", `
(enum_entry (simple_identifier) @name) @definition.constant
`)
	add("php", `
(enum_case name: (name) @name) @definition.constant
`)
	add("scala", `
(simple_enum_case . (identifier) @name) @definition.constant
(full_enum_case . (identifier) @name) @definition.constant
`)

	// C. An object-like macro that has a value is a constant; one with none
	// (an include guard, a feature switch) stands for nothing. An enum or a
	// union with a body is a type, as a struct is, and an enumerator a
	// constant. A declaration at file level that is not a prototype, a typedef
	// or an `extern` is a variable, or a constant when it is const: the
	// declarator is the name itself, or the name behind a pointer or an array.
	// The captures end in .cdecl, which the macro mask's guards leave out of
	// their count (cDeclTagSuffix).
	const cMacroEnumUnion = `
(preproc_def name: (identifier) @name value: (preproc_arg)) @definition.constant.cdecl
(enum_specifier name: (type_identifier) @name body: (enumerator_list)) @definition.type.cdecl
(union_specifier name: (type_identifier) @name body: (field_declaration_list)) @definition.type.cdecl
(enumerator name: (identifier) @name) @definition.constant.cdecl
`
	const cDeclarators = `[
  (identifier) @name
  (pointer_declarator declarator: (identifier) @name)
  (array_declarator declarator: (identifier) @name)
  (init_declarator declarator: (identifier) @name)
  (init_declarator declarator: (pointer_declarator declarator: (identifier) @name))
  (init_declarator declarator: (array_declarator declarator: (identifier) @name))
]`
	const notExtern = `"^(extern|typedef)[ \\t]"`
	const isConst = `"(^|[ \\t])const[ \\t*]"`
	add("c", cMacroEnumUnion+`
(translation_unit (declaration declarator: `+cDeclarators+`) @definition.variable.cdecl
  (#not-match? @definition.variable.cdecl `+notExtern+`) (#not-match? @definition.variable.cdecl `+isConst+`))
(translation_unit (declaration declarator: `+cDeclarators+`) @definition.constant.cdecl
  (#not-match? @definition.constant.cdecl `+notExtern+`) (#match? @definition.constant.cdecl `+isConst+`))
`)

	// C++. The same macros, enumerators and unions, and a function-like macro
	// as C records it. A const or constexpr at file or namespace level is a
	// constant. A mutable global is not recorded: `Widget w(1);` is read as a
	// construction (fixtures/langs/cpp), and the two cannot be told apart
	// where a macro stands in the type.
	add("cpp", cMacroEnumUnion+`
(preproc_function_def name: (identifier) @name) @definition.function.cdecl
(translation_unit (declaration (type_qualifier) @_q declarator: (init_declarator declarator: (identifier) @name)) @definition.constant.cdecl
  (#any-of? @_q "const" "constexpr"))
(declaration_list (declaration (type_qualifier) @_q declarator: (init_declarator declarator: (identifier) @name)) @definition.constant.cdecl
  (#any-of? @_q "const" "constexpr"))
`)
}
