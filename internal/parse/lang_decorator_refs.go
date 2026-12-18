package parse

// Uses of a name that no call pattern saw: a decorator written without
// parentheses, an annotation or attribute, and a method reference.
//
//   - A decorator applies its function when the definition is made, so
//     `@log` and `@functools.lru_cache` are calls of `log` and `lru_cache`, as
//     `@app.route("/x")` already was (Python, TypeScript, JavaScript).
//   - A Java or Kotlin annotation (`@Override`, `@Deprecated`, `@Suppress(...)`)
//     and a C# attribute (`[Serializable]`, `[Obsolete("x")]`) name a type: a
//     reference.type. C#'s attribute class is declared with an `Attribute`
//     suffix that the use leaves off; that use reaches only a class declared
//     without it.
//   - A Java method reference (`A::conv`, `this::show`, `System.out::println`)
//     and a Kotlin callable reference (`::conv`, `String::length`) name a
//     method without calling it: a reference.call.capture, which is read for its
//     receiver like a call and stored as a REFERENCES edge (resolve/infer
//     edgeKindFor). Kotlin's grammar reads `this::show` as a property access,
//     so that spelling is not seen; a C# method group passed as an argument
//     (`xs.ForEach(Show)`) is not told from a variable, and is not read.
func init() {
	add := func(language, patterns string) { supplements[language] += "\n" + patterns }

	add("python", `
(decorator (identifier) @name @reference.call)
(decorator (attribute attribute: (identifier) @name) @reference.call)
`)
	for _, l := range []string{"typescript", "tsx", "javascript"} {
		add(l, `
(decorator (identifier) @name @reference.call)
(decorator (member_expression property: (property_identifier) @name) @reference.call)
`)
	}
	add("java", `
(marker_annotation name: (identifier) @name) @reference.type
(annotation name: (identifier) @name) @reference.type
(method_reference (identifier) @name .) @reference.call.capture
`)
	add("kotlin", `
(annotation (user_type (type_identifier) @name .)) @reference.type
(annotation (constructor_invocation (user_type (type_identifier) @name .))) @reference.type
(callable_reference . (simple_identifier) @name @reference.call.capture .)
(callable_reference (_) . (simple_identifier) @name .) @reference.call.capture
`)
	add("c_sharp", `
(attribute name: (identifier) @name) @reference.type
`)
}
