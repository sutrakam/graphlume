package infer

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Which languages can call which
//
// A call resolves through a module system, and two languages that share none
// cannot reach each other's definitions however well a name matches. Measured
// on eight public projects (the 12 November 2026 measurement run): a C macro call bound
// to a JSON key, libc `write` to a Python function, `req.text()` to a Prisma
// column named `text`, `importlib.metadata.version()` to a `version` key in a
// YAML file, and every JavaScript `low` binding to a dependency line in
// package.json.
//
// languageFamilies is the whole table, and it is the only place the answer is
// written. A call in language X may bind to a definition in X, or in a
// language listed in the same family as X, and to nothing else. A language in
// no family calls only itself. There is no "unknown, so allow": a manifest, a
// schema or a configuration file has a language too, it is in no family, and
// that is exactly what keeps a call from binding to one.
var languageFamilies = [][]string{
	// One module system: ECMAScript modules, whatever the file's envelope.
	{"javascript", "typescript", "tsx", "jsx", "vue", "svelte", "astro"},
	// One linker. A header detected as C is included from C++ and the reverse.
	{"c", "cpp", "objc", "cuda", "arduino"},
	// One class path.
	{"java", "kotlin", "scala", "groovy"},
	// One runtime and one assembly model.
	{"c_sharp", "fsharp", "vb"},
	// Swift and Objective-C share a module map on Apple platforms.
	{"swift", "objc"},
	// Hack is PHP's descendant and still loads PHP.
	{"php", "hack"},
	// Elixir, Erlang and Gleam share the BEAM and call each other directly.
	{"elixir", "erlang", "gleam"},
}

// familyOf returns the languages that may call into each other with language,
// itself included. Never empty.
func familyOf(language string) []string {
	var out []string
	for _, fam := range languageFamilies {
		for _, l := range fam {
			if l != language {
				continue
			}
			for _, member := range fam {
				if !containsString(out, member) {
					out = append(out, member)
				}
			}
			break
		}
	}
	if !containsString(out, language) {
		out = append(out, language)
	}
	return out
}

func containsString(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// ImportStyle says how a language's import statements bind local names, which
// decides how a call qualified by a name is traced to a package.
type ImportStyle uint8

const (
	// ImportsNameNothing: the import table does not say what a qualifier
	// denotes. Rust's `use` and C#'s `using` bring names into scope without
	// the import row recording which; C and C++ include text. A qualifier in
	// these languages is identified by what it NAMES — a type, or a module by
	// its file — never by an import.
	ImportsNameNothing ImportStyle = iota

	// ImportsNameDirectories: an import path names a directory and binds its
	// last segment, or a written alias. Go.
	ImportsNameDirectories

	// ImportsNameClasses: an import path names a class by its file and binds
	// the class's own name. Java, Kotlin, Scala.
	ImportsNameClasses

	// ImportsNameModules: an import binds a module to an alias, or members of
	// a module to their names, and the rows say which. Python and ECMAScript.
	ImportsNameModules
)

// CallTraits is what resolution needs to know about how a language's calls
// reach definitions. One row per language, in callTraitsByLanguage.
type CallTraits struct {
	// Family lists the languages this one may bind a call into, itself
	// included. See languageFamilies.
	Family []string

	// ImplicitSelf reports that a bare name inside a type may denote a member
	// of that type: `save()` in a Java method is `this.save()`. Where false, a
	// bare call names a free function or a local definition and never a
	// method — Go, Rust, Python, JavaScript.
	ImplicitSelf bool

	// DynamicSelf reports that what a bare name is sent to is decided at run
	// time. In Ruby `get '/'` inside a block is a call on whatever `self` the
	// block is evaluated against, and a class gains methods from every module
	// it includes — none of which the index records. So a bare name may reach
	// a member of a type the call is not written in, and where the enclosing
	// type and its known ancestors do not declare it, the name's own evidence
	// (the same file, a required file) is weighed over every method, as a
	// weaker claim. In Java the same call can only be a member, an inherited
	// member or a static import, and anything else is not bound.
	DynamicSelf bool

	// PreprocessedVariants reports that a definition may be one of several
	// alternatives the preprocessor chooses between: C, C++ and CUDA's `#if`,
	// `#ifdef` and `#else`, as in a `compat_fs.c` that defines `cbm_fopen` once
	// for Windows and once for POSIX. Which one a build sees depends on flags
	// the source does not carry, so a call to a name that has two such
	// definitions, or one written under a conditional, cannot be bound to one of
	// them with confidence. Measured on the C corpus: of 1,018 wrong
	// bindings at medium, 976 were variants of one function.
	PreprocessedVariants bool

	// CallConstructs reports that calling a type by its name constructs one:
	// Python's `Account(...)`, Kotlin's `Queue()`, a Go conversion, a Rust
	// tuple struct. Where it does not hold a bare call can never denote a
	// type — Java and C# need `new`, JavaScript throws, and C has no such
	// expression at all — and a type of the call's name is not a candidate.
	// Measured on redis, where 37 C calls were bound to a `struct` of the
	// function's name.
	CallConstructs bool

	// CallConverts reports that a call of a type by its name converts a value
	// to the type and constructs nothing: Go's `RetryConditionFunc(f)` and
	// `time.Duration(n)`. Such a call is recorded as a REFERENCE to the type,
	// neither a CALL nor an INSTANTIATION of it (a Go value is constructed by
	// a composite literal, `T{}`, which is not written as a call).
	CallConverts bool

	// NewConstructs reports that the language constructs with a keyword and
	// the parser records each construction as a reference of kind
	// reference.call.new whose name is the TYPE: Java's and PHP's
	// `new Widget(3)`. Such a reference may bind to a class even though a bare
	// call in the language never can (CallConstructs is false), and binds to
	// nothing else. A language where a bare call constructs (Kotlin, Scala,
	// Python) needs no flag for it, and records its `new` the same way.
	NewConstructs bool

	// ClassBodyCode reports that code may stand directly in a type's body, with
	// no member around it: Kotlin's property initialisers and `init` blocks,
	// Scala's statements in an object or class (`test("x") { ... }`,
	// `val p = parser()`). The enclosing definition of such a call is the type
	// itself, and a bare name in it denotes a member of that type.
	ClassBodyCode bool

	// ExtensionCalls reports that a function declared outside any type can be
	// written as a call on a value: Kotlin's `fun String.shout()` called as
	// `"x".shout()`. The index records neither that a function is an extension
	// nor what it extends, so where no type declares a member of the called
	// name, the one free function of that name is what the call reaches.
	ExtensionCalls bool

	// NoFreeFunctions reports that every function is a member of a type: Java
	// and C#. A bare call there is a member of the enclosing type, an
	// inherited member, or a static import — and a candidate that seems to
	// belong to no type is an extraction artefact, not a function the call
	// could reach through an import or a neighbouring file. Measured on
	// Newtonsoft.Json, where the import and same-directory tiers bound bare
	// calls to such candidates and were right 10 times in 31.
	NoFreeFunctions bool

	// ValuesAreCallable reports that a constant or a variable may hold a
	// function, so that a call may name one: `export const parse =
	// _parse(Err)` is called as `parse(x)`. ECMAScript only. The cost is a
	// call that names a constant which holds something else, and the tier of
	// every rule that reaches one is the one measured for the language.
	ValuesAreCallable bool

	// ObjectsAreCallable reports that a singleton object can be called like a
	// function, as its `apply`: Scala's `os.exists(p)` for `object exists`. The
	// index holds an object as a class flagged singleton, which a call does
	// not construct, so it cannot otherwise denote it; see object.go.
	ObjectsAreCallable bool

	// Overloads reports that one type may declare several different methods
	// under one name, told apart by their parameters: Java, C#, C++, and Rust
	// through its trait impls (rustimpls.go). Where it
	// holds, knowing the type and the name still leaves a choice, and unless
	// the call's argument count makes it the binding names the first
	// declaration and is reported one tier down. Where it does not hold —
	// TypeScript's overload signatures are several declarations of ONE
	// function — the first declaration is the definition.
	Overloads bool

	// OpenTypes reports that a type's members may be declared outside the
	// file that declares the type: Go methods anywhere in the package, Rust
	// impl blocks, C++ definitions in a .cc beside the header, C# partial
	// classes, Ruby reopened classes. Where false a member lives in its type's
	// file and nowhere else.
	OpenTypes bool

	// TypesAreCapitalised reports that a name beginning with a capital letter
	// denotes a type or a constant, by the language's rules (Ruby) or by a
	// convention its tooling enforces (Java, C#, Rust, TypeScript). It lets a
	// capitalised qualifier that the repository defines nowhere be recorded as
	// external. Go and C, where case means something else or nothing, are
	// false.
	TypesAreCapitalised bool

	// ScopeNamesModule reports that `m::f()` may be a function `f` in the
	// module the FILE `m` defines: Rust's `messages::errored()` and
	// messages.rs.
	ScopeNamesModule bool

	// TypesAreGlobal reports that a type is visible to every file by its name
	// alone, with no import and no package to say where it came from, and that
	// the platform refuses two of one name: Apex, where a class `Foo` is the
	// same `Foo` from every directory of the org. A reference to a type that the
	// repository declares exactly once is then that type, not a guess from a
	// unique name, and is bound at `high` where every other language gives that
	// evidence `low`. It speaks only of a type: a function of a unique name keeps
	// the weaker tier. Erlang's modules are the same: a module is named by its
	// file, the runtime loads one module of a name, and the module is what a
	// `-behaviour(m)` names.
	TypesAreGlobal bool

	// Imports says how the import table binds names.
	Imports ImportStyle

	// ImportAliases reports that an import may rename the class it names, and the
	// parser records both rows: Groovy's `import a.b.Formatter as Fmt` is the
	// import of a.b.Formatter and an alias row, and `Fmt.format(x)` is a call on
	// Formatter. Where unset a row with an alias is not read as a class's rename,
	// which is what Java (which cannot write one), Kotlin and Scala have always had.
	ImportAliases bool

	// WildcardImports reports that `import a.b.*` brings every type of package
	// a.b into scope, and the import row is the package path. Where unset a
	// package import names no type, as it never has for Java and Scala. Groovy
	// and Kotlin set it.
	WildcardImports bool

	// ExternalRoots are the first segments of a qualified path that always
	// lie outside any repository: Rust's `std`, C++'s `std`, C#'s `System`.
	ExternalRoots []string

	// Measured holds the tiers this language's measurements earned for the
	// rules whose precision depends on the language. See ruleTiers.
	Measured ruleTiers

	// Builtins are type and namespace names the LANGUAGE defines, which need
	// no import and are in no repository: JavaScript's `Object` and `Math`,
	// Ruby's `String` and `Mutex`, Java's `String` and `System`. A call made
	// on one of them, where the repository defines no type of that name, is
	// external. Deliberately short: the names every program in the language
	// can use without declaring anything, not a model of a standard library.
	Builtins []string

	// LibraryTypes maps a library namespace to type names it exports that a
	// project also commonly declares (`Path`, `File`, `Task`). A file that
	// imports the namespace by name (`using System.IO;`) has that library
	// type in scope, so a call on the name binds to the repository's one type
	// of that name only as a lead: see libraryTypeInScope. Only the namespaces
	// whose types are called by their bare name, and only types with members
	// that are called on the type itself.
	LibraryTypes map[string][]string
}

// ruleTiers are the confidence tiers of the rules whose precision is a fact
// about the LANGUAGE rather than about the rule. Each was assigned from a
// hand-checked sample on a public project (docs/accuracy.md has the counts),
// against the floors that document states: `high` at least 86.8%, `medium` at
// least 60%. The zero value of each field is the tier a language with no
// measurement gets, which is the weakest the rule is ever given.
type ruleTiers struct {
	// UnknownReceiver is the tier of "exactly one type in the repository
	// declares a member of this name" for a call on a value whose type the
	// source does not state. Zero means low.
	//
	//	go          an unexported name, 105/108 against go/types  high
	//	go          an exported name, 1,832/1,909 of a type in
	//	            a package the file is in or imports       medium
	//	go          an exported name, 365/1,809 of any other  low
	//	c_sharp     22/24                                     medium
	//	java        11/12                                     medium
	//	rust        9/12                                      medium
	//	typescript  7/12, then 24/30 on zod (docs/accuracy.md,
	//	            "JavaScript, TypeScript and TSX")         medium
	//	javascript  1/5 on express                            low
	//	ruby        4/8, then 30/34 on rake (blind, two
	//	            AI judges, 2026-12-15)                    medium
	//	php         17/18 on psr7 (blind, AI judges)          medium
	//	cpp         3/12                                      low
	//
	// Go is alone at the top, and only for an unexported name, which no type of
	// another package can answer to. An exported one can be the standard
	// library's or a dependency's (`fs.Parse()`, `w.Write(b)`), and the source
	// does not say which: see UnexportedOnly.
	UnknownReceiver model.Confidence

	// NamedAfterType is the tier of "the receiver is named after the type that
	// declares the member". Zero means medium. Measured 54 right of 55 across
	// Go, Java, C++, Rust and Ruby, and high in those five; 33 right of 33 on
	// express, where the owner of a prototype or object method is the name its
	// callers give the object (`res.send`, `app.use`), and high in JavaScript.
	//
	// Rust, against rust-analyzer on rtk, regex-syntax and sqlparser (docs/accuracy.md,
	// "Rust against rust-analyzer"): a path or scope receiver 4 of 4 at high; a name
	// no declaration binds 35 of 35, held at medium; a variable declared without a
	// type 10 of 15, held at low (rustValueNameTier), and not at all where the call
	// that assigned it declares what it returns (rustReturnWins). High stays.
	//
	// Low in C#: 9 right of 21 on serilog (the whole tier, read edge by edge),
	// and every one of the 12 wrong is `log.Warning(...)` on an `ILogger log`
	// bound to the members of the static class `Log`. A C# type that cannot be
	// instantiated is named for what it does, and a variable of that name is
	// something else. The index does not say that a class is static.
	NamedAfterType model.Confidence

	// UnexportedOnly keeps UnknownReceiver and NamedAfterType above medium only
	// for a member no other package can declare: a Go name in lower case.
	// Measured against go/types on cobra, resty, zerolog, caddy and this
	// repository, right of all: the only member, unexported 477 of 480; named
	// after the type, unexported 38 of 39 and exported 726 of 774, but 9 of 37
	// on zerolog. An exported only member is in the table
	// above: medium, not high, because it was 75 of 111 on caddy.
	// Nearly every wrong one is a call that leaves the repository.
	UnexportedOnly bool

	// UniqueTypeName is the tier of a member binding whose type was identified
	// only as the one type of that name in the repository. Zero means medium.
	// Measured 31 of 33 on C# and 14 of 14 on Rust, where a type is routinely
	// used from another crate or namespace with no import the index can read.
	UniqueTypeName model.Confidence

	// Neighbour is the tier of "a free function of this name in the same
	// directory, though the language requires an import". Zero means medium.
	// Low for C++, where it measured 6 of 12.
	Neighbour model.Confidence

	// Extension is the tier of "a method-style call, no type declares a member
	// of that name, and exactly one free function has it". Zero means low.
	Extension model.Confidence
}

func (t ruleTiers) extension() model.Confidence {
	if t.Extension == "" {
		return model.ConfidenceLow
	}
	return t.Extension
}

func (t ruleTiers) unknownReceiver() model.Confidence {
	if t.UnknownReceiver == "" {
		return model.ConfidenceLow
	}
	return t.UnknownReceiver
}

func (t ruleTiers) namedAfterType() model.Confidence {
	if t.NamedAfterType == "" {
		return model.ConfidenceMedium
	}
	return t.NamedAfterType
}

// ofName is limit, lowered to medium for a member whose name another package's
// type can have. See UnexportedOnly.
func (t ruleTiers) ofName(name string, limit model.Confidence) model.Confidence {
	if first, _ := utf8.DecodeRuneInString(name); t.UnexportedOnly && unicode.IsUpper(first) {
		return weaker(limit, model.ConfidenceMedium)
	}
	return limit
}

func (t ruleTiers) uniqueTypeName() model.Confidence {
	if t.UniqueTypeName == "" {
		return model.ConfidenceMedium
	}
	return t.UniqueTypeName
}

func (t ruleTiers) neighbour() model.Confidence {
	if t.Neighbour == "" {
		return model.ConfidenceMedium
	}
	return t.Neighbour
}

// isObjectMember reports that a candidate is a method or accessor no type
// owns: in ECMAScript, one written in an object literal (`module.exports = {
// vary (field) {} }`, `get URL () {}`), which the index qualifies by the file
// alone. In a language with no implicit `this` such a member is a property of a
// value, and a call written with no receiver cannot reach it: the bare name is
// a function, a constant holding one, a class, or an import. Measured on koa,
// where 5 of 30 `high` edges bound the `vary`, `fresh`, `accepts` and `URL` of
// a package or of the platform to one of these.
//
// An import is different. `const { vary } = require('./response')` does bring a
// module's exported member into scope, and bindInModule still sees it.
func (s LanguageSpec) isObjectMember(c registry.SymbolIndexEntry) bool {
	return !s.Calls.ImplicitSelf && !s.Calls.DynamicSelf && c.Kind == string(model.KindMethod) && isModuleLevel(c)
}

// isBuiltinType reports whether the language itself defines a type or
// namespace of this name. Asked only after the repository was found not to.
func (s LanguageSpec) isBuiltinType(name string) bool {
	return containsString(s.Calls.Builtins, name)
}

var (
	scriptBuiltins = []string{
		"Object", "Array", "Math", "JSON", "Promise", "Number", "String", "Boolean", "Symbol",
		"Reflect", "Date", "Map", "Set", "WeakMap", "WeakSet", "RegExp", "Error", "TypeError",
		"RangeError", "BigInt", "Intl", "Proxy", "console", "process", "globalThis", "window",
		"document", "Buffer", "URL", "URLSearchParams", "Function", "Atomics", "ArrayBuffer",
		"Uint8Array", "Int32Array", "Float64Array", "DataView", "performance", "navigator",
		"localStorage", "sessionStorage", "crypto", "Response", "Request", "Headers",
	}
	javaBuiltins = []string{
		"String", "Math", "Object", "System", "Integer", "Long", "Double", "Float", "Boolean",
		"Character", "Byte", "Short", "Thread", "StringBuilder", "StringBuffer", "Class", "Enum",
		"Number", "Runtime", "Throwable", "Exception", "RuntimeException", "Error", "Iterable",
		"Comparable", "CharSequence", "Void", "StrictMath", "ThreadLocal", "ClassLoader",
	}
	// Apex: the namespaces and types Salesforce defines in `System` and its
	// siblings, which need no import and are in no repository. A call on one of
	// them is the platform's, not a class of the org that shares its name.
	apexBuiltins = []string{
		"System", "Database", "Schema", "Test", "Limits", "Trigger", "UserInfo", "Messaging",
		"ApexPages", "Site", "Auth", "Approval", "Label", "Crypto", "EncodingUtil", "JSON",
		"Math", "String", "Integer", "Long", "Double", "Decimal", "Boolean", "Date", "Datetime",
		"Time", "Id", "Blob", "Object", "List", "Set", "Map", "SObject", "Type", "Pattern",
		"Matcher", "Http", "HttpRequest", "HttpResponse", "Url", "URL", "Exception", "DmlException",
		"QueryException", "Savepoint", "Cache", "Metadata", "Process", "PageReference", "Apexpages",
		"Search", "Network", "Dom", "XmlStreamReader", "XmlStreamWriter", "Comparable", "Queueable",
		"Schedulable", "Batchable", "Callable", "StubProvider", "RestContext", "RestRequest",
		"RestResponse", "ConnectApi", "Flow", "EventBus", "Package", "Visualforce", "UserManagement",
	}
	// Solidity: the global objects and the value types, which need no import. A
	// call on one of them (`abi.encode`, `msg.sender.call`, `uint(x).max`) is the
	// language's, not a function of the repository that shares its name.
	solidityBuiltins = []string{
		"abi", "msg", "block", "tx", "type", "address", "payable", "string", "bytes", "bool",
		"uint", "int", "uint8", "uint16", "uint32", "uint64", "uint128", "uint256", "int8",
		"int16", "int32", "int64", "int128", "int256", "bytes1", "bytes4", "bytes8", "bytes16",
		"bytes32", "mapping", "this", "super",
	}
	rubyBuiltins = []string{
		"String", "Array", "Hash", "Mutex", "Time", "File", "Integer", "Float", "Struct", "Class",
		"Module", "Kernel", "Thread", "Set", "Proc", "Regexp", "IO", "Dir", "Symbol", "Range",
		"Comparable", "Enumerable", "Exception", "StandardError", "Object", "BasicObject",
		"Process", "Marshal", "Math", "Random", "Rational", "Complex", "Method", "Encoding",
		"Queue", "ConditionVariable", "Monitor", "Fiber", "ObjectSpace", "GC", "Signal", "ENV",
		"ARGV", "Numeric", "NilClass", "TrueClass", "FalseClass", "Data", "Enumerator",
	}
	crystalBuiltins = []string{
		"String", "Array", "Hash", "Mutex", "Time", "File", "Int", "Int8", "Int16", "Int32", "Int64",
		"Int128", "UInt8", "UInt16", "UInt32", "UInt64", "UInt128", "Float", "Float32", "Float64",
		"Bool", "Nil", "Char", "Symbol", "Range", "Regex", "Tuple", "NamedTuple", "Proc", "Pointer",
		"Slice", "StaticArray", "Set", "Deque", "Enum", "Struct", "Class", "Object", "Reference",
		"Value", "Number", "Comparable", "Enumerable", "Iterable", "Indexable", "Iterator", "Exception",
		"IO", "Dir", "Path", "Process", "Channel", "Fiber", "Math", "Random", "BigInt", "BigFloat",
		"BigDecimal", "JSON", "YAML", "XML", "CSV", "HTTP", "URI", "Log", "Colorize", "Spec", "STDOUT",
		"STDERR", "STDIN", "ARGV", "ENV", "ARGF", "Atomic", "Socket", "TCPSocket", "TCPServer",
		"OpenSSL", "Base64", "Digest", "Crypto", "Compress", "Benchmark", "Signal", "System", "Crystal",
		"GC", "Intrinsics", "Mutex", "WaitGroup", "UUID", "Unicode", "Time",
	}
	// gdscriptBuiltins are the engine's own classes and singletons, which a script
	// names without declaring.
	gdscriptBuiltins = []string{
		"Object", "RefCounted", "Resource", "Node", "Node2D", "Node3D", "Control", "CanvasItem", "CanvasLayer",
		"Sprite2D", "Sprite3D", "AnimatedSprite2D", "AnimationPlayer", "AnimationTree", "AudioStreamPlayer",
		"AudioStreamPlayer2D", "AudioStreamPlayer3D", "Area2D", "Area3D", "CharacterBody2D", "CharacterBody3D",
		"RigidBody2D", "RigidBody3D", "StaticBody2D", "StaticBody3D", "CollisionShape2D", "CollisionShape3D",
		"Camera2D", "Camera3D", "Timer", "Label", "Button", "TextureRect", "Panel", "Container", "HBoxContainer",
		"VBoxContainer", "GridContainer", "LineEdit", "TextEdit", "ProgressBar", "Tween", "SceneTree", "Viewport",
		"Window", "PackedScene", "Texture2D", "Image", "Mesh", "MeshInstance3D", "Material", "Shader", "Font",
		"Theme", "InputEvent", "InputEventKey", "InputEventMouse", "InputEventMouseButton", "InputEventAction",
		"Vector2", "Vector2i", "Vector3", "Vector3i", "Vector4", "Rect2", "Rect2i", "Transform2D", "Transform3D",
		"Basis", "Quaternion", "AABB", "Plane", "Color", "Array", "Dictionary", "String", "StringName", "NodePath",
		"RID", "Callable", "Signal", "PackedByteArray", "PackedStringArray", "PackedInt32Array", "PackedFloat32Array",
		"PackedVector2Array", "PackedVector3Array", "PackedColorArray", "RandomNumberGenerator", "FileAccess",
		"DirAccess", "JSON", "HTTPRequest", "HTTPClient", "WebSocketPeer", "ConfigFile", "Time", "OS", "Engine",
		"Input", "InputMap", "ProjectSettings", "ResourceLoader", "ResourceSaver", "AudioServer", "DisplayServer",
		"RenderingServer", "PhysicsServer2D", "PhysicsServer3D", "Performance", "ClassDB", "Marshalls", "Crypto",
		"Thread", "Mutex", "Semaphore", "GDScript", "Variant", "Math", "Geometry2D", "Geometry3D", "Expression",
		"RegEx", "EditorPlugin", "EditorInterface", "UndoRedo", "TileMap", "TileSet", "NavigationAgent2D",
		"NavigationAgent3D", "GutTest", "GUT",
	}
	rustBuiltins = []string{
		"String", "Vec", "Box", "Option", "Result", "Some", "Ok", "Err", "Rc", "Arc", "Cell",
		"RefCell", "HashMap", "HashSet", "BTreeMap", "BTreeSet", "VecDeque", "Path", "PathBuf",
		"OsString", "OsStr", "Cow", "Default", "Iterator", "Mutex", "RwLock", "Duration",
		"Instant", "u8", "u16", "u32", "u64", "u128", "usize", "i8", "i16", "i32", "i64", "i128",
		"isize", "f32", "f64", "char", "str", "bool",
	}
	csharpBuiltins = []string{
		"String", "Math", "Console", "Convert", "Object", "Enum", "Array", "Type", "Guid",
		"DateTime", "TimeSpan", "Int32", "Int64", "Double", "Decimal", "Boolean", "Char",
		"Activator", "Environment", "GC", "Nullable", "Tuple", "Task", "Interlocked",
		"string", "int", "long", "double", "decimal", "bool", "char", "object", "byte", "float",
	}
	// csharpLibraryTypes are the types of the base class library whose static
	// members are called on the bare type name after a `using`, and whose
	// names a project declares too. Measured by `Path.Combine`
	// under `using System.IO;` was bound at high to a project's own `Path`
	// in a namespace the file never imported.
	csharpLibraryTypes = map[string][]string{
		"System": {"Console", "Math", "Convert", "Environment", "Guid", "DateTime", "TimeSpan",
			"Activator", "Random", "Uri", "Array", "String", "BitConverter", "Buffer", "GC",
			"Version", "Lazy", "Tuple", "Enum", "TimeZoneInfo", "Nullable", "AppDomain"},
		"System.IO": {"Path", "File", "Directory", "FileInfo", "DirectoryInfo", "Stream",
			"StreamReader", "StreamWriter", "MemoryStream", "FileStream", "TextReader", "TextWriter"},
		"System.Collections.Generic":     {"List", "Dictionary", "HashSet", "Queue", "Stack", "Comparer", "EqualityComparer"},
		"System.Linq":                    {"Enumerable", "Queryable"},
		"System.Text":                    {"StringBuilder", "Encoding"},
		"System.Text.RegularExpressions": {"Regex"},
		"System.Text.Json":               {"JsonSerializer"},
		"System.Threading":               {"Thread", "Interlocked", "Monitor", "Timer", "Volatile"},
		"System.Threading.Tasks":         {"Task", "Parallel", "ValueTask"},
		"System.Net.Http":                {"HttpClient"},
		"System.Diagnostics":             {"Debug", "Trace", "Process", "Stopwatch", "Debugger"},
	}
	swiftBuiltins = []string{
		"String", "Int", "Double", "Float", "Bool", "Array", "Dictionary", "Set", "Character",
		"Optional", "Result", "Date", "Data", "URL", "UUID", "Error", "Substring", "Range",
		"JSONEncoder", "JSONDecoder", "NotificationCenter", "UserDefaults", "FileManager",
		"DispatchQueue", "Bundle", "Task", "Thread", "Timer", "ProcessInfo",
	}
	dartBuiltins = []string{
		"String", "int", "double", "num", "bool", "List", "Map", "Set", "Object", "Duration",
		"DateTime", "Future", "Stream", "Iterable", "Exception", "Error", "StateError",
		"ArgumentError", "Uri", "RegExp", "Runes", "Symbol", "Type", "Function", "Null",
		"Completer", "Timer", "Random", "Stopwatch", "StringBuffer", "BigInt", "Directory", "File",
	}
	objcBuiltins = []string{
		"NSObject", "NSString", "NSMutableString", "NSArray", "NSMutableArray", "NSDictionary",
		"NSMutableDictionary", "NSSet", "NSMutableSet", "NSNumber", "NSDate", "NSData", "NSURL",
		"NSError", "NSException", "NSFileManager", "NSUserDefaults", "NSBundle", "NSThread",
		"NSNotificationCenter", "NSProcessInfo", "NSJSONSerialization", "NSTimer", "NSRunLoop",
	}
	luaBuiltins = []string{
		"string", "table", "math", "os", "io", "coroutine", "debug", "utf8", "package", "_G", "_ENV",
	}
	goBuiltins = []string{
		"string", "error", "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16",
		"uint32", "uint64", "uintptr", "byte", "rune", "float32", "float64", "bool", "any",
		"complex64", "complex128",
	}
)

// callTraitsByLanguage is the table. A language absent from it gets
// defaultCallTraits, which claims the least: nothing implicit, nothing
// capitalised, no import knowledge.
var callTraitsByLanguage = map[string]CallTraits{
	"go":         {Measured: ruleTiers{UnknownReceiver: model.ConfidenceHigh, NamedAfterType: model.ConfidenceHigh, UnexportedOnly: true}, CallConstructs: true, CallConverts: true, OpenTypes: true, Imports: ImportsNameDirectories, Builtins: goBuiltins},
	"java":       {NewConstructs: true, NoFreeFunctions: true, Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium, NamedAfterType: model.ConfidenceHigh}, ImplicitSelf: true, Overloads: true, TypesAreCapitalised: true, Imports: ImportsNameClasses, ExternalRoots: []string{"java", "javax"}, Builtins: javaBuiltins},
	"apex":       {TypesAreGlobal: true, NewConstructs: true, NoFreeFunctions: true, Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium, NamedAfterType: model.ConfidenceHigh, UniqueTypeName: model.ConfidenceHigh}, ImplicitSelf: true, Overloads: true, TypesAreCapitalised: true, Builtins: apexBuiltins},
	"proto":      {TypesAreCapitalised: true, Imports: ImportsNameModules},
	"graphql":    {TypesAreGlobal: true, TypesAreCapitalised: true, Imports: ImportsNameModules},
	"solidity":   {NewConstructs: true, ImplicitSelf: true, TypesAreCapitalised: true, Imports: ImportsNameModules, Builtins: solidityBuiltins},
	"kotlin":     {Measured: ruleTiers{Extension: model.ConfidenceHigh}, WildcardImports: true, ClassBodyCode: true, ExtensionCalls: true, CallConstructs: true, ImplicitSelf: true, Overloads: true, TypesAreCapitalised: true, Imports: ImportsNameClasses, ExternalRoots: []string{"java", "javax", "kotlin"}, Builtins: javaBuiltins},
	"scala":      {Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium, NamedAfterType: model.ConfidenceHigh}, ObjectsAreCallable: true, ClassBodyCode: true, CallConstructs: true, ImplicitSelf: true, Overloads: true, TypesAreCapitalised: true, Imports: ImportsNameClasses, ExternalRoots: []string{"java", "javax", "scala"}, Builtins: javaBuiltins},
	"python":     {CallConstructs: true, TypesAreCapitalised: true, Imports: ImportsNameModules},
	"javascript": {Measured: ruleTiers{NamedAfterType: model.ConfidenceHigh}, CallConstructs: true, ValuesAreCallable: true, TypesAreCapitalised: true, Imports: ImportsNameModules, Builtins: scriptBuiltins},
	"typescript": {Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium}, CallConstructs: true, ValuesAreCallable: true, TypesAreCapitalised: true, Imports: ImportsNameModules, Builtins: scriptBuiltins},
	"tsx":        {CallConstructs: true, ValuesAreCallable: true, TypesAreCapitalised: true, Imports: ImportsNameModules, Builtins: scriptBuiltins},
	"vue":        {Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium}, CallConstructs: true, ValuesAreCallable: true, TypesAreCapitalised: true, Imports: ImportsNameModules, Builtins: scriptBuiltins},
	"svelte":     {Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium}, CallConstructs: true, ValuesAreCallable: true, TypesAreCapitalised: true, Imports: ImportsNameModules, Builtins: scriptBuiltins},
	"astro":      {TypesAreCapitalised: true, Imports: ImportsNameModules, Builtins: scriptBuiltins},
	"html":       {CallConstructs: true, ValuesAreCallable: true, TypesAreCapitalised: true, Imports: ImportsNameModules, Builtins: scriptBuiltins},
	"rust":       {Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium, NamedAfterType: model.ConfidenceHigh, UniqueTypeName: model.ConfidenceHigh}, CallConstructs: true, Overloads: true, OpenTypes: true, TypesAreCapitalised: true, ScopeNamesModule: true, ExternalRoots: []string{"std", "core", "alloc"}, Builtins: rustBuiltins},
	"ruby":       {Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium, NamedAfterType: model.ConfidenceHigh}, ImplicitSelf: true, DynamicSelf: true, OpenTypes: true, TypesAreCapitalised: true, Builtins: rubyBuiltins},
	"c_sharp":    {NewConstructs: true, NoFreeFunctions: true, Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium, NamedAfterType: model.ConfidenceLow, UniqueTypeName: model.ConfidenceHigh}, ImplicitSelf: true, Overloads: true, OpenTypes: true, TypesAreCapitalised: true, ExternalRoots: []string{"System", "Microsoft"}, Builtins: csharpBuiltins, LibraryTypes: csharpLibraryTypes},
	"cpp":        {PreprocessedVariants: true, Measured: ruleTiers{NamedAfterType: model.ConfidenceHigh, Neighbour: model.ConfidenceLow}, CallConstructs: true, ImplicitSelf: true, Overloads: true, OpenTypes: true, ScopeNamesModule: true, ExternalRoots: []string{"std"}},
	// C reads a neighbour the include did not name at low, as C++ does: a `static`
	// function of another file is not linkable, and a same-directory definition is
	// the only thing that tells a file's own helper from one it merely shares a
	// directory with. Measured on C code in this repository's reach (see CHANGELOG).
	"c": {Measured: ruleTiers{Neighbour: model.ConfidenceLow}, OpenTypes: true, PreprocessedVariants: true},
	// CUDA is C++ with kernels: the traits are C++'s (a `.cu` file includes a C++ header
	// and calls through the same linker), and the runtime's own names are external.
	"cuda": {PreprocessedVariants: true, Measured: ruleTiers{NamedAfterType: model.ConfidenceHigh, Neighbour: model.ConfidenceLow}, CallConstructs: true, ImplicitSelf: true, Overloads: true, OpenTypes: true, ScopeNamesModule: true, ExternalRoots: []string{"std", "thrust", "cub", "cooperative_groups", "nvcuda", "cuda"}},
	// A shader function is overloaded by its parameters, as a C++ one is.
	"glsl":       {Overloads: true},
	"hlsl":       {Overloads: true},
	"cmake":      {},
	"matlab":     {CallConstructs: true, ExternalRoots: []string{"matlab", "containers", "java", "javax", "py", "System"}},
	"fortran":    {CallConstructs: true, ExternalRoots: []string{"iso_fortran_env", "iso_c_binding", "omp_lib", "mpi", "ieee_arithmetic", "ieee_exceptions", "ieee_features"}},
	"php":        {Measured: ruleTiers{UnknownReceiver: model.ConfidenceMedium, NamedAfterType: model.ConfidenceHigh, UniqueTypeName: model.ConfidenceHigh}, NewConstructs: true, TypesAreCapitalised: true, Imports: ImportsNameClasses},
	"swift":      {CallConstructs: true, ImplicitSelf: true, Overloads: true, OpenTypes: true, TypesAreCapitalised: true, Builtins: swiftBuiltins},
	"dart":       {CallConstructs: true, ImplicitSelf: true, TypesAreCapitalised: true, Imports: ImportsNameModules, Builtins: dartBuiltins},
	"objc":       {OpenTypes: true, TypesAreCapitalised: true, Builtins: objcBuiltins},
	"lua":        {Imports: ImportsNameModules, Builtins: luaBuiltins},
	"bash":       {},
	"fish":       {},
	"commonlisp": {},
	"elisp":      {},
	"pascal":     {ImplicitSelf: true, Overloads: true, OpenTypes: true},
	"rego":       {},
	"powershell": {Measured: ruleTiers{UniqueTypeName: model.ConfidenceLow}},
	"elixir":     {ExternalRoots: []string{"Kernel", "Enum", "Map", "MapSet", "List", "String", "Keyword", "Tuple", "Integer", "Float", "Atom", "Regex", "Range", "Stream", "IO", "File", "Path", "System", "Process", "Task", "Agent", "GenServer", "Supervisor", "DynamicSupervisor", "Application", "Logger", "Code", "Module", "Macro", "Access", "Date", "DateTime", "Time", "NaiveDateTime", "Calendar", "URI", "Base", "Bitwise", "Inspect", "Node", "Port", "Registry", "Version", "Record", "Exception", "ExUnit", "Mix", "Ecto", "Phoenix", "Plug", "Jason"}},
	"r":          {ExternalRoots: []string{"base", "stats", "utils", "methods", "graphics", "grDevices", "datasets", "tools", "parallel", "compiler", "grid", "splines", "stats4"}},
	"erlang":     {TypesAreGlobal: true, ExternalRoots: []string{"erlang", "lists", "io", "io_lib", "maps", "string", "binary", "proplists", "gen_server", "gen_statem", "gen_event", "gen_fsm", "supervisor", "application", "ets", "dets", "mnesia", "file", "filename", "os", "timer", "calendar", "crypto", "rand", "random", "sets", "ordsets", "gb_trees", "gb_sets", "dict", "orddict", "queue", "array", "digraph", "logger", "code", "net_kernel", "rpc", "inet", "gen_tcp", "gen_udp", "ssl", "unicode", "re", "sys", "proc_lib", "init", "eunit", "ct", "math", "base64", "zlib", "erl_scan", "erl_parse", "epp", "persistent_term", "atomics", "counters", "cowboy", "ranch", "lager", "jsx", "jiffy", "meck"}},
	"clojure":    {ExternalRoots: []string{"clojure", "java", "javax", "cljs", "js", "goog", "Math", "System", "String", "Integer", "Long", "Double", "Thread", "Character", "Boolean", "Object", "Class", "Runtime", "StringBuilder", "Pattern", "UUID", "Instant", "LocalDate", "Duration", "File", "Files", "Paths"}},
	"julia":      {CallConstructs: true, ExternalRoots: []string{"Base", "Core", "Main", "LinearAlgebra", "Statistics", "Random", "Dates", "Test", "Printf", "Distributed", "SparseArrays", "Pkg", "Markdown", "Logging", "Libdl", "Sockets", "Serialization", "Unicode", "UUIDs", "REPL", "InteractiveUtils", "Mmap", "Downloads", "TOML", "DelimitedFiles", "Profile", "SHA", "Base64", "Threads", "JSON", "JSON3", "DataFrames", "CSV", "Plots", "HTTP"}},
	"haskell":    {CallConstructs: true, ExternalRoots: []string{"Prelude", "Data", "Control", "System", "Text", "GHC", "Numeric", "Foreign", "Debug", "Test", "Network", "Type", "Unsafe", "Language", "Hedgehog"}},
	"ocaml":      {ExternalRoots: []string{"Stdlib", "List", "Array", "String", "Bytes", "Char", "Int", "Int32", "Int64", "Float", "Bool", "Option", "Result", "Seq", "Fun", "Hashtbl", "Map", "Set", "Queue", "Stack", "Buffer", "Printf", "Format", "Scanf", "Printexc", "Sys", "Filename", "Unix", "Str", "Random", "Lazy", "Lexing", "Parsing", "Arg", "Gc", "Obj", "Marshal", "Digest", "Complex", "Bigarray", "In_channel", "Out_channel", "Uchar", "Either", "Fmt", "Logs", "Lwt", "Lwt_main", "Base", "Core", "Stdio", "Alcotest", "OUnit", "OUnit2", "Yojson", "Cmdliner", "Re", "Cstruct", "Eio", "Ppx_deriving", "Sexplib", "Sexp"}},
	"fsharp":     {ExternalRoots: []string{"System", "Microsoft", "FSharp", "List", "Seq", "Array", "Map", "Set", "String", "Option", "Result", "Async", "Task", "Printf", "Console", "Math", "File", "Path", "Directory", "Environment", "Char", "Int32", "Int64", "Double", "Decimal", "Convert", "DateTime", "DateTimeOffset", "TimeSpan", "Guid", "Lazy", "Object", "Seq", "Expecto", "Xunit", "NUnit", "FsCheck", "Newtonsoft", "Thoth", "Giraffe", "Fable", "Browser", "Feliz", "Elmish", "Swensen", "Unchecked", "Operators", "Checked", "ValueOption", "Nullable", "Regex", "Assert", "Tuple", "Unit", "Json", "Text", "IO", "Linq", "Collections", "Threading"}},
	"perl":       {ExternalRoots: []string{"CORE", "List", "Scalar", "Data", "File", "POSIX", "Carp", "Cwd", "Time", "Test", "Getopt", "IO", "Storable", "Encode", "JSON", "Text", "Term", "Sys", "Socket", "Fcntl", "Benchmark", "Digest", "MIME", "LWP", "HTTP", "URI", "DBI", "Moose", "Moo", "Try", "Path", "Exporter", "Math", "Hash", "Tie", "Env", "Errno", "English", "FindBin", "UNIVERSAL", "Config", "Devel", "Mojo", "Mojolicious", "Dancer", "Plack", "Cpanel", "Class", "B", "DB", "Safe", "Symbol", "Unicode", "Pod", "Params", "Module"}},
	"zig":        {Imports: ImportsNameModules, ExternalRoots: []string{"std", "builtin", "root"}},
	// Crystal is Ruby's shape with static types: open types, a bare name in a type may
	// be a member of it, and a type is global by name once a file that declares it is
	// compiled in (`require`), so a type the repository declares once is that type.
	"crystal":  {Measured: ruleTiers{NamedAfterType: model.ConfidenceHigh, UniqueTypeName: model.ConfidenceHigh}, ImplicitSelf: true, OpenTypes: true, TypesAreCapitalised: true, TypesAreGlobal: true, Builtins: crystalBuiltins},
	"gdscript": {TypesAreCapitalised: true, Builtins: gdscriptBuiltins},
	"hcl":      {},
	"d":        {NewConstructs: true, CallConstructs: true, TypesAreCapitalised: true, ExternalRoots: []string{"std", "core", "etc", "object"}},
	"rescript": {ExternalRoots: []string{"Js", "Belt", "Array", "List", "String", "Int", "Float", "Option", "Result", "Promise", "Dict", "Console", "Math", "JSON", "Date", "Map", "Set", "Pervasives", "Stdlib", "Exn", "Lazy", "Obj", "Null", "Nullable", "Type", "Error", "Symbol", "BigInt", "Intl", "RegExp", "Iterator", "Bool", "Char", "Bytes", "Buffer", "Webapi", "Dom", "React", "ReactDOM", "ReactEvent", "RescriptCore", "Core", "RescriptReactRouter", "Node", "Fs", "Path", "Process", "Global", "Jest", "Vitest", "RescriptMocha", "RescriptTest", "Zora", "Ava", "Test"}},
	"groovy":   {ImportAliases: true, WildcardImports: true, NewConstructs: true, Measured: ruleTiers{NamedAfterType: model.ConfidenceLow, UniqueTypeName: model.ConfidenceLow}, ImplicitSelf: true, Overloads: true, TypesAreCapitalised: true, Imports: ImportsNameClasses, ExternalRoots: []string{"java", "javax", "groovy"}, Builtins: javaBuiltins},
}

// callTraitsFor returns a language's row with its family filled in.
func callTraitsFor(language string) CallTraits {
	t := callTraitsByLanguage[language]
	t.Family = familyOf(language)
	if language == "html" {
		// One way only: a page's script calls what its linked scripts define,
		// and no module can call into a page.
		t.Family = append(familyOf("javascript"), "html")
	}
	return t
}

// languageOfCandidate is the language a candidate's file was indexed as, or
// failing that what its extension says. "" is unknown.
func languageOfCandidate(c registry.SymbolIndexEntry) string {
	if c.Language != "" {
		return c.Language
	}
	return languageOfPath(c.FilePath)
}

// canBind reports whether a reference in this language may bind to a
// candidate at all.
//
// Two tests, and neither is a guess about likelihood. The candidate is
// written in a language this one can call (languageFamilies). And for a CALL
// it is something a call can denote: a function, a method, or a type — whose
// call is its construction. A field, a constant, a table column, a
// configuration key and a dependency line are not callable, and a call bound
// to one of them was never a statement about the program. A supertype
// reference likewise denotes a type and nothing else.
//
// This filters candidates, which the notes at the top of resolver.go warn
// about: removing candidates removes the ambiguity that was protecting a
// caller (A19). The difference is that A19 removed candidates that were
// UNLIKELY and these are candidates that are IMPOSSIBLE, and that the effect
// was measured by hand on eight projects rather than argued; see
// docs/accuracy.md.
func (s LanguageSpec) canBind(c registry.SymbolIndexEntry, kind model.EdgeKind) bool {
	lang := languageOfCandidate(c)
	if lang != s.Name && !containsString(s.Calls.Family, lang) {
		return false
	}
	// A table is bound by the data-access pass, from SQL and ORM calls. A
	// name in code spelled like it (`req.user = …`) is a field or a
	// variable: bound by name it read as a write to table `user`.
	if c.Kind == string(model.KindTable) && s.Name != "sql" {
		return false
	}
	switch kind {
	case model.EdgeCalls:
		return isCallableKind(c.Kind) || (isConstructible(c) && (s.Calls.CallConstructs || s.Calls.NewConstructs)) ||
			(s.Calls.ValuesAreCallable && isValueKind(c.Kind)) || isMacroDefinition(c)
	case model.EdgeExtends, model.EdgeImplements:
		// An object is a type a receiver may name, and no supertype: it has
		// no subclass.
		return isTypeKind(c.Kind) && (c.Kind != string(model.KindClass) || !c.Singleton)
	default:
		return true
	}
}

// isCallableKind reports whether a symbol kind is something a call invokes.
func isCallableKind(kind string) bool {
	return kind == string(model.KindFunction) || kind == string(model.KindMethod)
}

// isValueKind reports whether a symbol kind is a constant or a variable.
func isValueKind(kind string) bool {
	return kind == string(model.KindConstant) || kind == string(model.KindVariable)
}

// isConstructible reports whether calling a symbol constructs one:
// `Account(...)`, `Point{}` written as a call, a Go conversion. An interface
// and a module are types and are not constructed by a call, and neither is a
// Kotlin or Scala object, a class with its one instance already made (see
// isObject).
func isConstructible(s registry.SymbolIndexEntry) bool {
	return s.Kind == string(model.KindClass) && !s.Singleton
}

// isTypeKind reports whether a symbol kind is a type: something a receiver may
// name and a supertype clause may list. A Ruby module is indexed as a package
// and is a type in this sense — it is included, extended and called on.
func isTypeKind(kind string) bool {
	switch kind {
	case string(model.KindClass), string(model.KindInterface), string(model.KindTypeAlias), string(model.KindPackage):
		return true
	}
	return false
}

// capitalised reports whether a name begins with an upper-case ASCII letter.
func capitalised(name string) bool {
	return name != "" && name[0] >= 'A' && name[0] <= 'Z'
}

// receiverSegments splits a receiver written as a path — `a.b`, `a::b`,
// `Rack::Mutex` — into its identifiers.
func receiverSegments(receiver string) []string {
	return strings.FieldsFunc(receiver, func(r rune) bool { return r == '.' || r == ':' })
}

// lastSegment is the final identifier of a receiver path: the thing the call
// was actually made on.
func lastSegment(receiver string) string {
	if i := strings.LastIndexAny(receiver, ".:"); i >= 0 {
		return receiver[i+1:]
	}
	return receiver
}
