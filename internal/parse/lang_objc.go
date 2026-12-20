package parse

import (
	"path"
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Objective-C: the C declarations (functions, typedefs, file-level
// variables) and the Objective-C ones (@interface, @implementation,
// @protocol, categories, methods, properties, instance variables).
//
// The inferred query is replaced because it tags every identifier of a method
// declaration (the parameter names too) as a method and finds no classes. The
// call references it provided are kept.
//
// A method is named by its whole selector, as the runtime names it:
// `- (void)scaleBy:(float)f animated:(BOOL)a` is `scaleBy:animated:`, `- (void)
// reset` is `reset` and `- (void)take:(id)a :(id)b` is `take::`. A message send
// is a call named the same way: [view scaleBy:2 animated:YES] is a reference to
// `scaleBy:animated:`. So `add:` and `add:to:` of one class are two names, and a
// message reaches only the method whose selector it spells (objcSelector).
//
// A category (`@interface Shape (Printing)`) and a class extension
// (`@interface Shape ()`) have the same tree as a class with a superclass:
// two identifiers, no field to tell them apart, and the parentheses are not
// nodes a pattern can name. They are told apart by the first words of the
// declaration's own text. A category is recorded under its own name; an
// extension has none and is not recorded.
func init() {
	registerDefinitions("objc", `
(call_expression (identifier) @name) @reference.call
(call_expression (field_identifier) @name) @reference.call

; A message send [receiver doThing:x with:y] is a call of doThing:with:, named here by its
; FIRST selector part, which is how the method is named where it is declared and defined (see
; below), so that a send and the method it reaches carry one name. The call node begins at the
; bracket, and the text from there to the name is the receiver (see objcReceiver in shape.go).
(message_expression receiver: (_) . method: (identifier) @name (#not-eq? @name "alloc")) @reference.call

; C functions
(function_definition (function_declarator . (identifier) @name)) @definition.function
(function_definition (pointer_declarator (function_declarator . (identifier) @name))) @definition.function

; @interface Name : Super, @interface Name, and @interface Name (Category)
(class_interface . (identifier) @name) @definition.class
  (#not-match? @definition.class "^@interface\\s+[A-Za-z0-9_]+\\s*\\(")
(class_interface . (identifier) (identifier) @name) @definition.class
  (#match? @definition.class "^@interface\\s+[A-Za-z0-9_]+\\s*\\(")
(class_implementation . (identifier) @name) @definition.class
  (#not-match? @definition.class "^@implementation\\s+[A-Za-z0-9_]+\\s*\\(")
(class_implementation . (identifier) (identifier) @name) @definition.class
  (#match? @definition.class "^@implementation\\s+[A-Za-z0-9_]+\\s*\\(")
(protocol_declaration . (identifier) @name) @definition.interface

; @interface Sub : Base extends Base: a message Sub does not declare is
; looked for on Base and its ancestors
(class_interface superclass: (identifier) @name) @reference.extends

; methods, declared or defined; "+" and "-" alike
(method_declaration (method_type) . (identifier) @name) @definition.method
(method_definition (method_type) . (identifier) @name) @definition.method

; @property and instance variables
(property_declaration (struct_declaration (struct_declarator [(identifier) @name (pointer_declarator (identifier) @name)]))) @definition.field
(property_declaration (struct_declaration (struct_declarator (function_declarator (parenthesized_declarator (block_pointer_declarator (identifier) @name)))))) @definition.field
(instance_variable (struct_declaration (struct_declarator [(identifier) @name (pointer_declarator (identifier) @name)]))) @definition.field

; typedefs
(type_definition (struct_specifier) (type_identifier) @name .) @definition.class
(type_definition (enum_specifier) (type_identifier) @name .) @definition.class
(type_definition (union_specifier) (type_identifier) @name .) @definition.class
(type_definition [(type_identifier) (primitive_type) (sized_type_specifier)] (type_identifier) @name .) @definition.type_alias
(type_definition (function_declarator (parenthesized_declarator [(block_pointer_declarator (type_identifier) @name) (pointer_declarator (type_identifier) @name)]))) @definition.type_alias

; file-level variables with an initialiser (constants when const), and without one
; when the declaration starts with a storage class or a built-in type; a plain
; "Foo bar;" is not told apart from a function whose return-type macro the
; grammar does not know. A storage class written as a macro (FOUNDATION_EXPORT,
; UIKIT_EXTERN) is an extern declaration, which is not a definition; and a
; declaration that begins with some other word (NS_ASSUME_NONNULL_BEGIN, read as
; its type) is a macro the grammar glued to the next line, not a variable.
(translation_unit (declaration (init_declarator . [(identifier) @name (pointer_declarator (identifier) @name) (pointer_declarator (pointer_declarator (identifier) @name))])) @definition.variable)
(translation_unit (declaration (type_qualifier) @_q (init_declarator . [(identifier) @name (pointer_declarator (identifier) @name)])) @definition.constant
  (#match? @_q "^const$"))
(translation_unit (declaration (init_declarator . (pointer_declarator (type_qualifier) @_q (identifier) @name))) @definition.constant
  (#match? @_q "^const$"))
(translation_unit (declaration . [(storage_class_specifier) @_s (primitive_type) (sized_type_specifier)] [(identifier) @name (pointer_declarator (identifier) @name)] .) @definition.variable
  (#not-match? @definition.variable "^extern\\b")
  (#not-match? @_s "^[A-Z_][A-Z0-9_]*$"))
(translation_unit (declaration . (type_qualifier) [(primitive_type) (sized_type_specifier)] [(identifier) @name (pointer_declarator (identifier) @name)] .) @definition.variable
  (#not-match? @definition.variable "^extern\\b"))
`, true)
}

func init() {
	registerImportFix("objc", objcImport)
	treeTagAdders["objc"] = objcSelectorNames

	// A method's parameters and a message's arguments are its selector's parts:
	// `+ make:(id)a with:(int)b` takes two and `[A make:1 with:2]` passes two,
	// while `make:` alone takes one. The index names all of them `make`, so the
	// count is what tells `transformerUsingForwardBlock:` from
	// `transformerUsingForwardBlock:reverseBlock:`. A variadic method (`, ...`)
	// takes any number and is not counted.
	paramCountQueries["objc"] = `
(method_definition (method_type) . (identifier) @name) @params
(method_declaration (method_type) . (identifier) @name) @params
`
	argCountQueries["objc"] = `
(message_expression receiver: (_) . method: (identifier) @name) @args
`
	arityDialects["objc"] = arityDialect{custom: objcSelectorParts}
}

// objcSelectorParts counts the parts of a method's selector that take a value:
// the method_parameter children of a declaration or definition, the `:` tokens
// of a message.
func objcSelectorParts(n *ts.Node, lang *ts.Language, _ []byte) (int, bool) {
	count := 0
	message := n.Type(lang) == "message_expression"
	for _, kid := range n.Children() {
		if kid == nil {
			continue
		}
		switch kid.Type(lang) {
		case "method_parameter":
			if !message {
				count++
			}
		case ":":
			if message {
				count++
			}
		case "...":
			return 0, false
		}
	}
	return count, true
}

// objcImport names the file a quoted #import or #include reaches without its
// extension, so that `#import "Cart.h"` covers Cart.h and the Cart.m beside it,
// which is where the methods it declares are defined.
//
// A quoted include is looked for beside the including file first and then on
// the header search paths, which the source does not state. Both readings are
// recorded: the path as written, which the resolver matches against the end of
// any header's path, and the path joined to the importing file's directory,
// which is the longer and so the better match when such a header exists. A
// repository with two Pricing.h under different directories is told apart by
// the one that sits where the include says.
//
// A framework header, `#import <Mantle/Mantle.h>`, names the header Mantle.h of
// the framework Mantle. Where the header sits on disk is the build's choice (a
// framework's headers are copied from wherever its target keeps them), so it is
// recorded by the header's own name, and reaches a repository header only when
// the repository builds that framework. A system framework's header
// (`<Foundation/Foundation.h>`) matches no repository file and reaches nothing.
// An angle include with no framework (`<stdio.h>`) is a system header and is
// not recorded.
func objcImport(filePath string, imp Import) []Import {
	if raw := strings.TrimSpace(imp.Path); strings.HasPrefix(raw, "<") {
		fw, header, ok := strings.Cut(strings.Trim(raw, "<>"), "/")
		if !ok || fw == "" || strings.Contains(header, "/") || path.Ext(header) != ".h" {
			return nil
		}
		framework := imp
		framework.Path = strings.TrimSuffix(header, ".h")
		if framework.Path == "" {
			return nil
		}
		return []Import{framework}
	}
	p := path.Clean(imp.Path)
	if ext := path.Ext(p); ext == ".h" || ext == ".hpp" || ext == ".m" || ext == ".mm" {
		p = p[:len(p)-len(ext)]
	}
	if p == "" || p == "." || strings.HasPrefix(p, "..") || p[0] == '/' {
		return nil
	}
	written := imp
	written.Path = p
	out := []Import{written}
	if dir := path.Dir(filePath); dir != "." {
		rooted := imp
		rooted.Path = path.Join(dir, p)
		out = append(out, rooted)
	}
	return out
}

// objcSelectorNames renames the method definitions and declarations and the
// message sends the query tagged by their first selector part to their whole
// selector (objcSelector). The tag's range is the method or the message.
func objcSelectorNames(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	for i := range tags {
		t := &tags[i]
		if t.Kind != "definition.method" && t.Kind != "reference.call" {
			continue
		}
		n := root.NamedDescendantForByteRange(t.Range.StartByte, t.Range.EndByte)
		for n != nil && n.StartByte() == t.Range.StartByte && n.EndByte() == t.Range.EndByte {
			if sel, ok := objcSelector(n, lang, src); ok {
				t.Name = sel
				break
			}
			n = n.Parent()
		}
	}
	return tags
}

// objcSelector is the whole selector of a method declaration or definition, or
// of a message send: each keyword part followed by its colon, `URLSession:
// task:didCompleteWithError:`, or the single word of a selector that takes
// nothing, `reset`. A parameter with no keyword (`take:(id)a :(id)b`) adds its
// colon alone. ok is false for any other node.
func objcSelector(n *ts.Node, lang *ts.Language, src []byte) (string, bool) {
	var b strings.Builder
	switch n.Type(lang) {
	case "method_definition", "method_declaration":
		// A keyword part is the identifier in front of a parameter. A word after
		// the last parameter is a macro the grammar read as an identifier
		// (`initWithName:(NSString *)n NS_DESIGNATED_INITIALIZER;`), and the
		// first word alone names a method that takes nothing.
		first, pending, params := "", "", 0
		for _, kid := range n.Children() {
			if kid == nil {
				continue
			}
			switch kid.Type(lang) {
			case "identifier":
				if first == "" {
					first = kid.Text(src)
				}
				pending = kid.Text(src)
			case "method_parameter":
				b.WriteString(pending)
				b.WriteByte(':')
				pending = ""
				params++
			}
		}
		if params == 0 {
			b.WriteString(first)
		}
	case "message_expression":
		for i, kid := range n.Children() {
			if kid == nil {
				continue
			}
			if kid.Type(lang) == ":" {
				b.WriteByte(':')
			} else if n.FieldNameForChild(i, lang) == "method" {
				b.WriteString(kid.Text(src))
			}
		}
	default:
		return "", false
	}
	if b.Len() == 0 {
		return "", false
	}
	return b.String(), true
}

// objcSwiftName matches the name an Objective-C declaration is imported into
// Swift under: NS_SWIFT_NAME(add(_:count:)), CF_SWIFT_NAME(...) and
// __attribute__((swift_name("add(_:count:)"))). Group 1 or 2 is the name.
var objcSwiftName = relazy.New(`\b(?:NS|CF)_SWIFT_NAME\s*\(\s*([A-Za-z_][\w.]*\s*\([\w:\s]*\))\s*\)|\bswift_name\s*\(\s*"([A-Za-z_][\w.]*\([\w:]*\))"\s*\)`)

// withObjCSwiftName makes a method's signature carry the Swift name its
// declaration gives it, written NS_SWIFT_NAME(name(labels:)): the resolver
// reads it from there to bind a Swift call of that name to the method
// (resolve/infer/swiftobjc.go). The signature is the declaration's first
// line, cut at a length, and a long declaration puts the macro on its last,
// so the clause is added when the signature does not already show it.
func withObjCSwiftName(sig string, src []byte, start, end uint32) string {
	if int(end) > len(src) || start >= end {
		return sig
	}
	m := objcSwiftName.FindSubmatch(src[start:end])
	if m == nil {
		return sig
	}
	name := string(m[1])
	if name == "" {
		name = string(m[2])
	}
	name = strings.Join(strings.Fields(name), "")
	clause := "NS_SWIFT_NAME(" + name + ")"
	if strings.Contains(strings.Join(strings.Fields(sig), ""), clause) {
		return sig
	}
	return strings.TrimSpace(sig) + " " + clause
}
