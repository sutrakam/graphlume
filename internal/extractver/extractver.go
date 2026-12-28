// Package extractver names the version of the code that turns one file into
// rows, per language.
//
// A content hash proves a file's source did not change; it cannot prove that
// this build extracts the same rows from it. Until this package, any build
// change re-parsed every file (pipeline.diffAgainst). With it, a file is
// trusted when the version recorded with it is Of(its language) now, or a
// later one: see Stale. Versions only go up, and an entry is never removed.
//
// Bump Shared when a change can alter rows for every language (the walker,
// the registry's row shape, the analyze core). Bump one entry of perLanguage
// when the change is confined to that language's extractor or grammar.
// TestVersionsMoveWithTheExtractors fails until one of them is decided.
package extractver

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Shared is the version every language's extraction shares.
//
// 4: a syntax tree exactly one level past the query depth bound is counted as
// past it whatever its deepest nodes are, in every language, and a masked
// re-parse is held to the same bound.
//
// 5: rows changed in several languages at once: no outbound calls from Go or
// JS/TS test files; Spring routes name package-private handlers, take each
// class's own prefix and read the path attribute (Java, Kotlin); and the cgo
// backend's queries anchor Go consts and vars, read a decorated Python
// function once and define TypeScript function-valued bindings.
//
// 6: the extractor sources moved past the golden without a decision: stated
// receiver types read in one pass per scope, TSX receivers typed as
// TypeScript's, signature hashes, and wider secret redaction of symbol text.
// Several can change stored rows, so every file is re-read once.
//
// 7: the extractor sources again moved past the golden without a decision
// (the golden last followed them before batches 4, 8, 11 and 14 merged):
// leading doc comments and rationale comments on symbols, byte order marks
// blanked before every scanner, COBOL PERFORM/CALL references, proto and
// GraphQL type references, embedded-code and template files, assignment
// writes, and the new analyzers' edges. They change stored rows in many
// languages, so every file is re-read once. The per-language bumps below for
// generic arguments (java 2, c_sharp 1, typescript 2, tsx 1) are covered by
// this one too.
//
// 8: the definition text index holds each definition's doc comment beside its
// name, and a row for each documented type, constant and variable. That
// changes stored rows in every language, so every file is re-read once.
//
// 9: an OpenAPI or Swagger spec yields an operation node per operation, and
// an architecture decision record a decision node. Files read before keep
// no such rows, so every file is re-read once.
//
// 10: a byte order mark or a CRLF line ending no longer shifts spans or loses
// definitions (F#, ReScript, Nim, YAML), JavaScript generator functions and
// Rust unions are definitions, and a C# call to a System type named like a
// project type is no longer bound high. Stored rows change in many
// languages, so every file is re-read once.
//
// 11: more routes (Sinatra, Grape, Play, Koa, hapi, Vapor), more ORMs
// (Diesel, SeaORM, Doctrine, Ecto, Exposed, Knex, Kysely, MyBatis mappers),
// CloudFormation and GitLab CI files, so every file is re-read once.
//
// 12: a call on the value of another call (`newReq().set(1).done()`) is
// linked to that call and recorded at its own name, in Go, Java, C#,
// TypeScript, PHP, Kotlin, Rust, Scala, Swift and Dart; Go functions declare
// return types; C# calls on expressions and generic calls are tagged. Stored
// rows change in many languages, so every file is re-read once.
//
// 13: gotreesitter v0.59.0 parses every grammar through its C-matching
// runtime and ships new inferred tag queries, so trees, recovery and the
// tagged calls change in many languages at once (C++ reads qualified template
// arguments, F# reads member constraint calls, Go explicit instantiations and
// D qualified calls take new shapes). Every file is re-read once.
//
// 14: a signature, doc comment or rationale comment longer than its limit is
// redacted before it is cut, so a credential the limit cuts through is
// replaced whole. Rows written before can hold the first bytes of one, in
// any language, and only reading the file again removes them.
//
// 15: the SQL analyser no longer reports a common table expression's name, a
// table function, the argument after FROM in EXTRACT, SUBSTRING, TRIM and
// OVERLAY, the operand of IS DISTINCT FROM, DUAL, or a word inside a
// dollar-quoted or escape string or a MySQL `#` comment as a table. SQL is
// read from string literals in every language, so rows written before can
// hold such a table anywhere, and only reading the file again removes it.
//
// Also 15 (both changes ship in 1.1.0, the first release to write 15):
// configuration reads are recognised in Ruby, PHP, Elixir, C#, Rust, Kotlin
// and Prisma schemas, through same-file wrappers, pydantic settings
// fields and zod env schemas, and as placeholders in configuration values;
// Python settings modules declare their upper-case constants; Terraform
// var./local./module. references and Helm .Values are reads of the key they
// name. Config usage rows change in many languages, so every file is re-read
// once.
// 15: the analysis every file goes through stages more: an ORM use of a
// model another file declares (a reference the binding pass resolves), the
// tables a migration, a dbt model, a Room or SQLModel class declares, a
// dispatch through a mediator, job or event bus, a Kafka topic named by a
// constant, a Redis list used as a queue; and the parsers record a type hint,
// a ::class name, a container registration's type arguments and a module
// passed by name as uses. These rows change in most languages, so every
// file is re-read once.
//
// Also 15: a route handler written as a function literal records the
// literal's columns, so its symbol holds the literal and not the route call
// around it (analyze/api Route.InlineStartCol).
//
// 16: a SQL statement that writes one table and reads others records a write
// of the first and a read of the rest, not both of every one (analyze/db
// Statement.AccessOf). SQL is read in every language's string literals, so
// every file is re-read once.
//
// 17: SQL in PHP, Ruby, Rust, C# and heredoc strings that span lines, tables a
// query joins, and a message topic only where a broker's own client is called
// (analyze); routes registered in more styles, with paths held in constants
// (analyze/api); a C++ class defined outside its scope, and what a Go call's
// file is built for (parse). These rows change in most languages, so every
// file is re-read once.
const Shared = "17"

// perLanguage is each language's own version; a language not listed is 0.
// Keys are the language names files are stored with (model.File.Language).
//
// go 3, java 1, python 1, typescript 1: a file the pure-Go runtime fails on is
// read by the C runtime in a cgo_parser build, lone-CR-normalised.
//
// go 4: `res, err := f()` links res to f, each name of `a, b := x, y` is
// typed by its own value, a type assertion `v.(*T)` states T, and a struct
// field of a func type (or of a plain named type) is flagged callable
// (parse/shape.go, parse/lang_go_fields.go).
//
// go 5: a dot import (`import . "pkg"`) is recorded with the alias "."
// (parse/queries.go).
//
// java 2, c_sharp 1, typescript 2, tsx 1: references keep the generic
// arguments of supertype clauses and stated receiver types, with the file's
// own type parameters recorded as "?" (parse/typeargs.go).
//
// c_sharp 2, cpp 1, cuda 1, hlsl 1, php 1, java 3, scala 1, crystal 1, apex 1:
// named declarations that were recall gaps are definitions:
// namespaces (C#, C++, CUDA, HLSL, PHP), C# operators and finalizers, C++
// `using` aliases and concepts, PHP constants, Java annotation elements and
// interface constants, Scala abstract vals and vars, Crystal annotation types
// and Apex triggers.
//
// typescript 3, tsx 2, javascript 1: a top-level constant built by `new C()`,
// or declared with a type, records that type (parse/returns.go).
//
// python 2: `self.x` is typed only when every assignment of the class agrees,
// also from a stated parameter, a local, or a call whose definition declares
// its return type, and a subclass in the same file has its base's
// (parse/pyscope_attrs.go).
//
// typescript 4, tsx 3, javascript 2: a top-level constant that holds what a
// call returned is a definition when the file invokes it by name (`const got =
// create(); got('/')`) or exports it as its default; `a?.(x)` and `a!(x)` are
// calls (parse/lang_javascript.go, parse/shape.go).
//
// typescript 5, tsx 4, javascript 3: `export * from './x'` and `export { a }
// from './x'` add an `export` row beside the plain one, so a name imported
// from a barrel file is followed to the file that defines it
// (parse/import_bindings.go); a function-valued entry of a top-level
// `const x = { ... }` is a method of x, and a constant the file invokes that
// holds `cond ? f : g` is a definition (parse/lang_javascript.go).
//
// typescript 6, tsx 5, javascript 4: a call of a local initialised by one
// plain call (`const use = make(); use()`) carries that call's position, so
// the resolver can follow it to the function make returns (parse/shape.go).
//
// rust 1: calls inside the arguments of an expression macro (`assert_eq!`,
// `vec!`, `println!`) are references (parse/lang_rust_macroargs.go).
//
// c 9, cpp 11, objc 11: the type defined right after a macro alone on its line
// (`LIB_NAMESPACE_BEGIN`) is a definition (parse/cmacro.go).
//
// rust 9: functions and types written inside a macro (`proptest!`, a
// project's own, a macro_rules! rule) are definitions
// (parse/lang_rust_macroitems.go).
//
// kotlin 2 (1: a call on `Cmd()` or `Cmd<T>(x)` is made on the class Cmd): a
// type alias stores its target as its return type and extends it; a value
// whose stated type is a type parameter is a value of its bound; a chained call
// made on a construction is recorded at its own name (parse/returns.go,
// parse/lang_kotlin.go, parse/shape.go).
// kotlin 3: `val b = Type.make(x)`, a call whose last name is not capitalised,
// does not state that b is a `Type.make` (parse/shape.go).
// kotlin 4: a primary constructor on the line after its class's name, with a
// comment or a modifier other than a visibility before it, no longer costs the
// class body (parse/mask_kotlin.go).
// c 1: a call in the body of a function-like macro is a reference made by the
// macro, and a use of a macro defined in the same file stands for the calls its
// body makes (parse/lang_c_macrobody.go).
// c 2: a function defined through a macro, `TEST(name) { ... }`, is a function
// named by its argument, and so is `int (name)(void) { }` (parse/lang_c.go).
// c 3: an include of a source file, `#include "dict.c"`, is marked
// CSourceInclude (parse/lang_includes.go).
//
// scala 2, apex 2, d 1: Scala vals and vars with a value in a class, object or
// trait body are fields; Apex fields, constants and properties are fields; a D
// template (and a mixin template's) is a package that owns its members.
//
// c_sharp 3: a generic method call the grammar reads as two comparisons
// (`var r = Build<T>(a, b)`) is a call (parse/lang_c_sharp.go).
//
// ruby 3: the name of a method defined inside another is not a bare call,
// and an attribute declared in a block no class or module encloses is not a
// method of the file (parse/lang_ruby_bare.go).
// ruby 4: a call on a local records the call the local was assigned from,
// `Time.now` with no arguments included (parse/shape.go producerOnlyLanguages,
// parse/returns.go producerOf).
//
// gomod 1: a requirement a replace directive points at a directory on disk is
// not a dependency node (analyze/deps/manifest.go).
//
// c_sharp 4: local functions are definitions (`A.Run.<locals>.Go`), and a
// constructor is a function scope rather than a type named after its class
// (parse/lang_c_sharp.go, parse/shape.go).
//
// c_sharp 5: a definition inside an `#if` branch is flagged conditional, as a
// C one is (parse/private.go).
//
// c_sharp 6: a call on a receiver written with type arguments
// (`Policy<int>.Handle()`) is flagged, so the generic class is told from the
// non-generic one of the same name (parse/typeargs.go).
//
// cpp 4: a nested namespace definition (`namespace gfx::priv`) is named by its
// innermost segment, and a bare call after a block's `using a::b::f;` is
// recorded as `a::b::f()`; a call made on a named cast (`static_cast<T&>(x)`)
// is made on a T; a call of a local that holds a lambda is a call of that
// value (parse/lang_cpp_macros.go, parse/lang_cpp_using.go, parse/shape.go).
//
// c 4 (and cpp 4): the line scan of an oversized file reads a function
// defined at the margin as a function (parse/linescan.go).
//
// c 5, cpp 5: an oversized file is parsed in pieces cut at top-level
// boundaries, so its definitions are parsed ones and its calls are read
// (parse/pieces.go).
//
// typescript 7, tsx 6, javascript 5: a name a top-level destructuring reads
// from an object the repository does not define (`const { assign } =
// Object`) is a definition, flagged an alias, when the file calls or exports
// it (parse/lang_javascript.go).
//
// php 3: a docblock `/** @var Adapter $a */` written just before `$a = ...`
// states the class the local holds (parse/php_qualified.go).
//
// go 6: a composite literal of a named type (`T{}`, `&pkg.T{}`) is recorded
// as a construction of that type (parse/lang_go.go).
//
// lua 1: a bare base-library call the file does not bind is dropped; calls inside a closure that is neither a definition nor a call
// argument, with no definition around it, are not recorded as the top
// level's, and a bare call of a local holding a standard-library member or a
// call's result is dropped; a table built inside a function that the file
// declares functions on is a variable (parse/lang_lua_closures.go).
// bash 1: `\. file` (a `.` with the alias lookup escaped) is recorded as an
// import of the file, including where the grammar joins that line to the
// command before it (parse/queries.go).
// lua 2: `local function f` and `local f = ...` are flagged private: a local
// of the chunk, which no other file names bare (parse/private.go).
// dart 1: a parameter of a method or function, function-typed ones included
// (`R orElse()`, `R Function() f`), is declared in its body's scope, so a call
// of it is a call of a value and the parameter is no longer a field of the
// class (parse/shape.go).
//
// scala 3: `new pkg.Type[T](x)` is a construction of Type (parse/lang_scala.go).
//
// elixir 1: a function named like a module attribute (`derive`, `type`) is
// called, a module attribute (`@x ...`) is no call, and `import M` and
// `alias M` of one module are two rows (parse/lang_elixir.go, shape.go,
// lang_modules.go).
// haskell 1: an equation in an instance body is a method qualified by the
// class (`Functor.fmap`), and a default in a class body is that class's method
// (parse/lang_haskell.go).
// haskell 2: the module header's export list is read into export rows (`module
// C.D` passes on C.D; the functions listed are one row of the module's own
// name) (parse/lang_haskell.go).
// haskell 3: a data constructor applied as the right-hand side of an equation
// is a call (of its type, where one has its name), and an instance method
// written as an operator is a method (parse/lang_haskell.go).
// objc 1: a framework header `#import <Kit/Kit.h>` is recorded as an import
// of the header by its name (parse/lang_objc.go), and a `+` method is flagged
// singleton (parse/private.go); a method and a message carry the number of
// selector parts that take a value as their arity (parse/lang_objc.go).
// objc 2: `@interface Sub : Base` records that Sub extends Base
// (parse/lang_objc.go).
// objc 3: a method's declared return class and a property's or instance
// variable's declared class are recorded as its return type
// (parse/returns.go).
// objc 4: `[self class]` is recorded as a message to the class the method is
// written in, and `[self alloc]` as one to a new instance of it
// (parse/shape.go).
// objc 5: a message written over several lines carries its arity
// (parse/generic.go).
// java 4, kotlin 5, scala 4, c_sharp 7, cpp 7: a parameter list with default
// values, a variable tail or a C# extension method's `this` records the range
// of argument counts it allows instead of no count (parse/arity_langs.go,
// generic.go countParams).
// julia 1: a method written on another module's function (`function
// Base.length(itr::T)`) carries model.SymbolFlagAddsMethod (parse/lang_julia.go
// juliaQualifiedName).
// zig 1: a local or parameter whose declaration states a type (`var eds:
// std.ArrayList(T)`, `out: *std.ArrayList(u8)`), or is made by a call on a
// `std.` path, types the calls made on it, and a decl literal (`= try
// .initCapacity(...)`) is a call on the declared type (parse/shape.go
// declareZig).
//
// python 5: a call written in a decorator, in a parameter's default value or
// annotation, or in a return annotation is flagged as part of the definition's
// header, so its caller is the scope the definition is written in
// (parse/pyscope.go).
//
// typescript 8, tsx 7, javascript 6: no row the parser writes changed. A
// compiler-proven edge now starts from the innermost indexed definition that
// holds it (a nested function, an arrow bound to a name, a method of a local
// class), and an index made before holds the same call twice, from the outer
// function at exact and from the inner one at high. Reading the files again
// is what removes the outer one (resolve/scipimport).
//
// swift 1, dart 2: the supertypes a declaration lists are references, so a
// class, struct, enum, actor, protocol, extension, mixin or extension type
// extends or implements what it names (parse/inheritance_more.go).
// cuda 2, hlsl 2, crystal 2, d 2, fortran 1, fsharp 1, gdscript 1, graphql 1,
// julia 1, matlab 1, objc 6, ocaml 1, powershell 1, elixir 2, haskell 4: the
// supertypes a declaration lists are references (base clauses, `<`, `<:`,
// inherit, extends, implements, adopted protocols, `@behaviour`, a class
// context), so the declaration extends or implements what it names
// (parse/inheritance_resolved.go).
// c_sharp 7, rust 4, java 4, typescript 8, tsx 7, vue 1, svelte 1, astro 1,
// kotlin 5, php 4, scala 4, c 6, cpp 7, swift 2: enum members are constants
// (they had no symbol, or the catch-all kind function in Kotlin, PHP and
// Scala); C# fields and delegates, a Rust `mod name;`, C and C++ object-like
// macros with a value, enumerators, unions and C enums, C file-level variables
// and constants, C++ function-like macros and namespace-level constants are
// definitions; a Swift name in backticks is stored without them
// (parse/symbol_kinds.go, parse/lang_swift.go).
// dart 3: a member of an extension type is qualified by it (parse/shape.go).
// bash 1: `\. file` is an import, as `. file` is (parse/queries.go).
// objc 7: a definition named after a statement keyword (`if`, `while`) is
// never recorded, so a conditional mask whose parse read one is no longer
// refused for it (parse/generic.go, parse/keywords.go); an availability macro
// at the end of a property, method or typedef is masked (parse/cmacro.go).
// objc 8: a method and a message are named by the whole selector,
// `URLSession:task:didCompleteWithError:`, not its first part
// (parse/lang_objc.go).
// bash 2: a case pattern with a glob in front of a single-quoted space
// (`--only=*' '*)`) is masked, so the script after it is read
// (parse/mask_bash.go).
// elixir 3: a function carries its arity and a call the arity it passes (a pipe
// one more); a capture `&f/1` is a reference, not a call; `defimpl` implements
// its protocol and `use Mod` is a reference to Mod (parse/lang_elixir_arity.go,
// parse/lang_elixir.go, parse/inheritance_resolved.go).
// perl 1, r 1, haskell 5, erlang 1, clojure 1: Perl `use parent`, `use
// base`, `use Mojo::Base` and `@ISA`, R `setClass(contains=)` and R6
// `inherit=`, a Haskell instance for a named type, an Erlang `-behaviour` and a
// Clojure record's or type's protocols are supertype references; an R6 class
// made with `R6::R6Class` is a class (parse/lang_perl_parents.go,
// parse/lang_erlang.go, parse/inheritance_resolved.go, parse/lang_r.go).
// perl 2: an attribute declared with `has` is an accessor method of its package
// (parse/lang_perl_has.go).
// java 5, kotlin 6, c_sharp 8, python 5, typescript 9, tsx 8, javascript 6:
// an annotation or attribute is a type reference, a method or callable
// reference is a capture, and a decorator without parentheses is a call
// (parse/lang_decorator_refs.go, parse/pyscope.go).
// lua 2: `M.f = function` inside a file-level do or if block, and `M["f"] =
// function`, are functions (parse/lang_lua.go).
// zig 1: a struct, enum, union or opaque type declared in a function body is a
// class with its members (parse/lang_zig.go).
// dart 4: a mixin's members are qualified by it (parse/shape.go).
//
// elixir 4: a clause head with a default argument records the range of counts
// it takes (parse/lang_elixir_arity.go elixirParamRange) instead of none.
//
// ruby 4, php 4, python 5: routes read from the syntax tree and the URL the
// application serves. A Sinatra route block is a function symbol and its bare
// helper names are calls (parse/lang_ruby_sinatra.go); Rails routes files are
// interpreted (scope, singular resources, param:, devise_for); Laravel
// Route::resource reads its controller and options array, Symfony parameters
// drop their entity mapping; Django url() entries are routes, Flask methods=
// takes a tuple or a set, FastAPI app.mount prefixes a sub-application
// (analyze/api).
//
// python 6: a DRF viewset whose class is in another file than its urlconf
// yields no routes from the urlconf alone (MountPythonRouters derives them
// from the class), and class bases written over several lines are read.
//
// typescript 8, tsx 7, javascript 6, go 7, c_sharp 7, kotlin 5, rust 4: route
// readers read call expressions (api/callscan.go): an HTTP client request is
// no route, a route handler written as a function literal gets a symbol of its
// own, and wrapped Axum, Actix builder, minimal-API Map, Fastify plugin, chi
// With and koa-router del routes are read.
// typescript 9, tsx 8, javascript 7, rust 5: Express and Koa in-file mounts
// are read as calls, Apollo cache typePolicies are no resolvers, and a Rust
// builder route keeps its handler's module path.
//
// go 8: a route no longer carries the r.Use middleware of every router of
// its file; the route guard pass reads which routes a Use covers.
// go 9: flag.Bool("name", ...) declares the configuration key name, and the
// key is read where the flag's value is used, not on the defining line
// (analyze/config/usage.go).
// python 7: a Flask module's `app.config['K'] = v` declares the
// configuration key K where it is set and is no read of it
// (analyze/config/usage.go).
//
// typescript 10, tsx 9, javascript 8: an entry of a GraphQL resolver map is
// a method of its type (Launch.isBooked), the handler of a root field's
// route; a field a gql template's SDL declares is a field symbol; an RTK
// Query endpoint (getPost: builder.query(...)) is a function
// (parse/lang_javascript.go, analyze/api/graphql_schema.go).
// vue 1, svelte 1, astro 1: a template's event handlers, bindings and
// interpolations are calls of the script's functions, and an index.svelte or
// index.vue defines the component its directory names (parse/sfc_template.go,
// parse/sfc.go).
//
// markdown 1: a credential in a heading is redacted in the heading's name
// (parse/lang_markdown.go).
// caddy 1, disassembly 1, jq 1, nim 1: these four grammars are no longer part
// of GraphLume (internal/grammarset), so a file an earlier build recorded
// under one of them is read again once and keeps no rows from that grammar.
//
// typescript 11, tsx 10, javascript 9, vue 2, svelte 2, astro 2: a call of
// a name destructured under its own name from a call's result (`const {
// updateUser } = useUserStore(); updateUser(u)`) carries that call and the
// kind suffix .destructured, at the top of a module as in a function
// (parse/shape.go); the resolver binds it to the producer file's function
// of that name (infer/destructured.go).
//
// swift 3: a call records the count of arguments it passes (parse/arity_langs.go),
// read to choose among the Objective-C selectors a Swift name imports.
//
// go 9: a gin route on "/" of a group made for one path (`g := r.Group("/api/ping")`;
// `g.GET("/", func(c *gin.Context) {...})`) keeps its func literal handler
// (analyze/api/routes_go_calls.go sameRouteTail).
//
// lua 3: a local taken from a required module's table at the top of the file
// (`local P = test_env.P`) is a member row of that module's import
// (parse/lang_lua_fields.go), which a bare call of the local binds through.
//
// go 10: both go 9 changes together, the gin one-path group handler above and
// the flag declared at its definition and read at its use (analyze/config/usage.go).
//
// yaml 1, json 1, toml 1, properties 1, xml 1: a translation or locale file
// (config/locales/en.yml, public/locales/de/common.json, an XLIFF or .resx
// catalogue under a locale directory) is one node of kind locale, and its keys
// and placeholders are no longer configuration declarations and reads
// (analyze/config/locale.go). A file read before keeps a configuration key
// per entry until it is read again.
//
// typescript 12, tsx 11, javascript 10, vue 3, svelte 3, astro 3: a call on
// a module-level const assigned once from a call (`const userStore =
// useUserStore()`, then `userStore.updateUser(u)` in a handler) carries that
// call, as a call on a function's local does (parse/shape.go); the resolver
// binds it to the producer file's function of that name
// (infer/destructured.go memberOfProducerFile).
//
// python 8, rust 6, kotlin 7, scala 5: a definition written directly in the
// body of a type (a Python class, a Rust impl or trait, a Kotlin class,
// interface, object or companion, a Scala class, trait, object or enum) is a
// method, not a function (parse/memberkind.go). A Kotlin or Scala `object` is a
// class flagged singleton, no longer a variable, and a Scala companion object
// is not a symbol of its own: its members are its class's.
//
// gettext 1: a gettext catalogue (.po, .pot) is read, though no grammar claims
// it, and becomes one locale node (analyze/config/locale.go). It has no
// language, so its version is recorded by its format (ForFile); a catalogue
// an earlier build recorded with the version of a file of no language is read
// once more.
//
// julia 2: a method records its positional parameter count (a default makes a
// range, a splat an open tail, keyword parameters are not counted) and a call
// its positional argument count (parse/arity_julia.go), so a call reaches the
// method of its count.
//
// swift 4: a function, initialiser or protocol requirement records its
// parameter count (a default value makes a range, a variadic parameter an
// open tail) and a call counts every trailing closure (parse/arity_langs.go),
// so overloads of different lengths are told apart.
//
// objc 9: a method renamed for Swift (NS_SWIFT_NAME, CF_SWIFT_NAME, the
// swift_name attribute) carries NS_SWIFT_NAME(name(labels:)) in its signature
// (parse/lang_objc.go), which the resolver reads to bind a Swift call of the
// new name (resolve/infer/swiftobjc.go).
//
// swift 5: a call records its argument labels in type_args, and a declaration
// whose signature does not show its own carries them there
// (parse/lang_swift_labels.go), so overloads of one length are told apart.
//
// c 7, cpp 8, objc 10, cuda 3, hlsl 3: a `#define` ends on its own last line
// instead of covering the line after it (parse/generic.go, directiveRange).
// swift 6: such a declaration carries its parameters' types beside its labels,
// so a trailing closure chooses the overload that can take one. An init, a
// deinit and a subscript are named under their type (`Foo.init`). A selector
// `@objc(pay:note:)` states above a declaration is in front of its signature.
//
// python 9, rust 7, elixir 5, lua 4, ocaml 2, javascript 11: an import written
// in a function, a block or a module's body records the part of the file it
// holds in, and a name destructured from one `require` is bound whatever the
// number of names (parse/import_scopes.go, parse/import_bindings.go).
//
// go 11, rust 7, c 8, cpp 9, typescript 13, tsx 12, javascript 11, scala 6,
// r 2, lua 4, dart 5, and vue 4, svelte 4, astro 4 for the scripts they hold: a
// call of a name that a loop, a catch clause, a pattern, a closure or a local
// declaration binds at that point is recorded as a call of a local value; one
// of a definition nested in the function around it is joined to that
// definition; and definitions in functions with no name are named apart when
// one file has several of them (parse/locals.go).
//
// cairo 1, cobol 1, fortran 2, crystal 3, authzed 1, jinja2 1: forms the
// grammar cannot read are put into ones it can, or read from the text, before
// the definitions are taken (parse/mask_*.go, parse/lang_jinja2.go).
// cuda 4, arduino 1, thrift 1, commonlisp 1, hack 1, mojo 1, scheme 1,
// squirrel 1, v 1, starlark 1, d 3, pascal 1, haxe 1: members are named under
// the type that holds them, and definitions the grammar's own query leaves out
// are read (parse/lang_*.go of each).
// gdscript 2: the script a `class_name X extends "..."` line names is an import.
//
// kotlin 8, go 11, typescript 13, tsx 12, rust 7, swift 7, scala 6: a type alias
// carries the type it stands for (parse/returns.go). Kotlin also records a
// delegated interface (`: Repo by i`) as a supertype, and the receiver of the
// lambda a bare call is written in (parse/lang_kotlin_lambda.go).
//
// c_sharp 9: a `using` alias records its name; an indexer is a field named
// `this[]`; a `foreach` states its variable's type.
//
// php 5: a call of a namespaced function carries the namespace it is written with.
//
// cpp 9, cuda 4: a pure virtual function is a method, and a range `for` states
// its variable's type; a value typed by a template's parameter has no known
// type. java 6: a record's compact constructor is a method, and an
// enhanced `for`, `instanceof` and a type pattern state their variable's type.
//
// typescript 13, tsx 12, javascript 11: a method of a top-level object literal
// belongs to the constant that holds it. vue 4, svelte 4, astro 4: the same in
// their scripts, and a Svelte snippet's header is not a call.
//
// ruby 5: a prepended module is told apart from an included one. clojure 2: the
// head of a method in a protocol, type or record is not a call. fsharp 2: a
// member and an `interface ... with` belong to their type. dart 5: the calls of a
// cascade. solidity 1: a constructor, `receive` and `fallback` belong to their
// contract. html 1: a page's inline scripts. sql 1: Transact-SQL routines.
//
// Raised once more for changes made together: go 12, typescript 14, tsx 13, javascript 12, rust 8, cpp 10, cuda 5, scala 7, dart 6, vue 5, svelte 5, astro 5.
//
// d 3, fortran 2, cuda 4, starlark 1, squirrel 1, cairo 1: a call of a name a
// parameter or local declaration binds is recorded as a call of a local value
// (parse/locals_more.go). D's nested functions are qualified by the function
// around them, and a Fortran `use` records its renamed names and the unit it
// holds in, and a submodule what it extends (parse/lang_fortran.go).
//
// zig 2: what a function-local or returned struct holds is qualified by the
// function, and a name taken from an imported file is an import of it.
//
// glsl 1, hlsl 4: a function records its parameter count and a call its
// argument count (parse/arity_langs.go); HLSL calls written with a namespace
// or a struct in front are references.
//
// Raised once more for changes made together: cuda 6, d 4, fortran 3, starlark 2, squirrel 2, cairo 2.
//
// "" 2 (a file of no language; 1 is what a gettext catalogue, which has no
// language either, is recorded with), hyprlang 1, llvm 1, commonlisp 1,
// linkerscript 1, rst 1, apex 3, d 3, v 1, json 2: more files are given a
// language, by name (Dockerfile.dev, go.work, requirements/base.txt,
// .gitignore) or as plain text, and extensions several formats share are told
// apart by content (langdetect). A file recorded under the old answer is read
// once more.
//
// Raised once more for changes made together: commonlisp 2, v 2, d 5.
//
// fish 1, rego 1: their definitions and calls are read; fish had definitions
// only and rego neither. commonlisp 3, elisp 1, pascal 2: calls are recorded.
// swift 8, zig 3: a call behind a prefix operator (`!ready()`). php 6: a call
// by `namespace\f()` and by `\f()`. clojure 3: `deftest` is a definition.
// rust 10: calls are read in every macro but those that hold another
// language. sql 3: psql's own lines and COPY's rows are blanked before the
// script is read.
//
// gettext 3: no rows change. Its number stays above the one for files of no
// language (""), because a catalogue an earlier build could not name carries
// that one, and Stale tells earlier from later by the number.
var perLanguage = map[string]int{"gomod": 1, "go": 12, "java": 6, "python": 9, "typescript": 14, "c_sharp": 9, "tsx": 13,
	"javascript": 12, "rust": 10, "cpp": 11, "cuda": 6, "hlsl": 4, "php": 6, "scala": 7, "crystal": 3, "apex": 3, "d": 5,
	"ruby": 5, "kotlin": 8, "c": 9, "lua": 4, "dart": 6, "elixir": 5, "haskell": 5, "objc": 11, "bash": 2, "zig": 3, "julia": 2,
	"swift": 8, "vue": 5, "svelte": 5, "astro": 5, "fortran": 3, "fsharp": 2, "gdscript": 2, "graphql": 1, "matlab": 1,
	"ocaml": 2, "powershell": 1, "perl": 2, "r": 2, "erlang": 1, "clojure": 3, "caddy": 1, "disassembly": 1, "jq": 1, "nim": 1,
	"markdown": 1, "yaml": 1, "json": 2, "toml": 1, "properties": 1, "xml": 1, "gettext": 3, "cairo": 2, "cobol": 1, "authzed": 1,
	"arduino": 1, "thrift": 1, "commonlisp": 3, "hack": 1, "mojo": 1, "scheme": 1, "squirrel": 2, "v": 2, "starlark": 2,
	"jinja2": 1, "pascal": 2, "haxe": 1, "solidity": 1, "html": 1, "sql": 3, "glsl": 1, "": 2, "hyprlang": 1, "llvm": 1,
	"linkerscript": 1, "rst": 1, "elisp": 1, "fish": 1, "rego": 1}

// Of is the extractor version for a language: Shared, a dot, its own number.
func Of(language string) string {
	return fmt.Sprintf("%s.%d", Shared, perLanguage[language])
}

// ForFile is the version recorded with a file: Of its language, or, for a
// file of no language that is read by its format (a gettext catalogue), Of
// that format.
func ForFile(language, path string) string {
	if language == "" {
		if f := textFormat(path); f != "" {
			return Of(f)
		}
	}
	return Of(language)
}

// Stale reports whether a file recorded with version must be read again by
// this build although its content is unchanged. A file of no language is
// versioned as well: which files have one is decided by the build that read
// it. The question is only for a file that was read; one the walk skipped
// without reading (binary, over the size limit) has nothing to go stale.
//
// A version later than this build's is not stale. Two builds can hold one
// index at once (a server started before an upgrade, a watcher started after
// it), and if each read again what the other had read, neither would finish.
// The later build's rows are kept; a full rebuild replaces them.
func Stale(version, language, path string) bool {
	mine := ForFile(language, path)
	if version == mine {
		return false
	}
	shared, lang, ok := parseVersion(version)
	if !ok {
		return true
	}
	myShared, myLang, _ := parseVersion(mine)
	return shared < myShared || shared == myShared && lang < myLang
}

// parseVersion reads the two numbers of a version Of wrote.
func parseVersion(v string) (shared, lang int, ok bool) {
	a, b, _ := strings.Cut(v, ".")
	shared, err := strconv.Atoi(a)
	if err != nil {
		return 0, 0, false
	}
	if lang, err = strconv.Atoi(b); err != nil {
		return 0, 0, false
	}
	return shared, lang, true
}

// textFormat names the format of a file no grammar claims that is still read
// and turned into rows by its extension, or "".
func textFormat(path string) string {
	i := strings.LastIndexAny(path, `./\`)
	if i < 0 || path[i] != '.' {
		return ""
	}
	switch strings.ToLower(path[i:]) {
	case ".po", ".pot":
		return "gettext"
	}
	return ""
}

// Describe lists the versions, one per line, for the guard test's golden.
func Describe() string {
	keys := make([]string, 0, len(perLanguage))
	for k := range perLanguage {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("shared " + Shared)
	for _, k := range keys {
		name := k
		if name == "" {
			name = "(none)"
		}
		fmt.Fprintf(&b, "\n%s %d", name, perLanguage[k])
	}
	return b.String()
}
