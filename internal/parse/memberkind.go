package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Methods and functions in Python, Rust, Kotlin and Scala.
//
// A definition written directly in the body of a type is a method; any other
// is a function. That is the line Go (a declaration with a receiver) and Java
// (every declaration is in a class) already draw, and the one the index's
// readers draw: an outline lists a class's methods under it, a dead-code
// answer reads a method and a function differently, and a count of methods is
// a count of what the types declare. The inferred queries of these four
// grammars tag every definition a function, so a class's members were counted
// with the free functions.
//
//	Python   a def in a class body, decorated or not (@staticmethod,
//	         @classmethod, @property)
//	Rust     an fn in an impl or a trait, an associated fn without self too,
//	         as a Java static method is a method
//	Kotlin   a fun in the body of a class, interface, object, companion object
//	         or enum class, an extension declared there too
//	Scala    a def in the body of a class, trait, object, enum or given
//
// A def nested in a function or a method stays a function: it is local to the
// body, as a closure is. So does an extension declared at the top of a file,
// Kotlin's `fun String.ext()` and Scala's `extension (s: String) def ext`: it
// is called like a method of its receiver, and resolved through the receiver
// it names (Symbol.Extends), but no type declares it, so it is listed with
// the file's functions, not among the members of a class.
//
// Only the kind changes. The qualified name was already the owner's
// (`a.py:C.m`), which is how a call finds the member.

// memberParents maps a language to the node types whose body holds members,
// keyed by the body's type, then the owner's.
var memberParents = map[string]map[string]map[string]bool{
	"python": {
		"block": {"class_definition": true},
	},
	"rust": {
		"declaration_list": {"impl_item": true, "trait_item": true},
	},
	"kotlin": {
		"class_body":      {"class_declaration": true, "object_declaration": true, "companion_object": true},
		"enum_class_body": {"class_declaration": true},
	},
	"scala": {
		"template_body":      {"class_definition": true, "trait_definition": true, "object_definition": true, "enum_definition": true, "given_definition": true},
		"with_template_body": {"given_definition": true},
		"enum_body":          {"enum_definition": true},
	},
}

// functionNodes are the definition nodes the member rule judges, per language.
var functionNodes = map[string]map[string]bool{
	"python": {"function_definition": true},
	"rust":   {"function_item": true, "function_signature_item": true},
	"kotlin": {"function_declaration": true},
	"scala":  {"function_definition": true, "function_declaration": true},
}

// memberMethods returns the refiner that tags a function definition written
// directly in a type's body as a method.
func memberMethods(language string) definitionRefiner {
	bodies, fns := memberParents[language], functionNodes[language]
	return func(root *ts.Node, lang *ts.Language, _ string, _ []byte, tags []ts.Tag) map[uint32]definitionFix {
		var fixes map[uint32]definitionFix
		byRange := newDescIndex(root)
		for _, tag := range tags {
			if !strings.HasPrefix(tag.Kind, "definition") || kindFromTag(tag.Kind) != model.KindFunction {
				continue
			}
			name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
			if name == nil {
				continue
			}
			def := name.Parent()
			if def == nil || !fns[def.Type(lang)] {
				continue
			}
			body := def.Parent()
			if body != nil && body.Type(lang) == "decorated_definition" {
				body = body.Parent()
			}
			if body == nil {
				continue
			}
			owners := bodies[body.Type(lang)]
			if owner := body.Parent(); owners == nil || owner == nil || !owners[owner.Type(lang)] {
				continue
			}
			if fixes == nil {
				fixes = map[uint32]definitionFix{}
			}
			fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.method"}
		}
		return fixes
	}
}

// Kotlin and Scala objects.
//
// An `object` is a class with one instance: it is indexed as a class carrying
// the singleton flag (model.SymbolFlagSingleton, which SCIP calls a
// SingletonClass), so a search, an outline or a count finds it with the
// classes, and the resolver still tells it from a class it may construct (an
// object is not constructed) or extend (an object is not a supertype).
//
// A companion is not a symbol of its own. It is the class's: its members are
// qualified under the class (`C.create`), which is how `C.create()` finds
// them, and a second class symbol of the same name would compete with the
// class for every construction and every `extends C`. Kotlin's `companion
// object` was never tagged, named or not. A Scala object is a companion when
// a class, trait or enum of its name is declared beside it, in the same scope
// of the same file, as the language requires; that object's symbol is
// dropped, and its members stay where they are, under the name they share.

// kotlinObjects flags every `object` declaration a singleton.
func kotlinObjects(root *ts.Node, lang *ts.Language, _ string, _ []byte, tags []ts.Tag) map[uint32]definitionFix {
	var fixes map[uint32]definitionFix
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if !strings.HasPrefix(tag.Kind, "definition") {
			continue
		}
		name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if name == nil {
			continue
		}
		if decl := name.Parent(); decl == nil || decl.Type(lang) != "object_declaration" {
			continue
		}
		if fixes == nil {
			fixes = map[uint32]definitionFix{}
		}
		fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.class", flags: model.SymbolFlagSingleton}
	}
	return fixes
}

// scalaCompanionOwners are the declarations a same-named object beside them
// is the companion of.
var scalaCompanionOwners = map[string]bool{"class_definition": true, "trait_definition": true, "enum_definition": true}

// scalaObjects flags an `object` a singleton, or drops it when it is the
// companion of a class, trait or enum declared beside it.
func scalaObjects(root *ts.Node, lang *ts.Language, _ string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	var fixes map[uint32]definitionFix
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if !strings.HasPrefix(tag.Kind, "definition") {
			continue
		}
		name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if name == nil {
			continue
		}
		decl := name.Parent()
		if decl == nil || decl.Type(lang) != "object_definition" {
			continue
		}
		fix := definitionFix{kind: "definition.class", flags: model.SymbolFlagSingleton}
		if scalaHasCompanionClass(decl, lang, src, name.Text(src)) {
			fix = definitionFix{drop: true}
		}
		if fixes == nil {
			fixes = map[uint32]definitionFix{}
		}
		fixes[tag.NameRange.StartByte] = fix
	}
	return fixes
}

// scalaHasCompanionClass reports whether a class, trait or enum named name is
// declared beside the object decl.
func scalaHasCompanionClass(decl *ts.Node, lang *ts.Language, src []byte, name string) bool {
	scope := decl.Parent()
	if scope == nil {
		return false
	}
	for _, sib := range scope.Children() {
		if sib == nil || sib == decl || !scalaCompanionOwners[sib.Type(lang)] {
			continue
		}
		if n := sib.ChildByFieldName("name", lang); n != nil && n.Text(src) == name {
			return true
		}
	}
	return false
}

// chainRefiners runs refiners in order over the same tags. A later refiner's
// fix of a tag is merged into an earlier one's: a drop stands, and a name, a
// kind or an owner the later one states replaces the earlier one's; flags are
// added.
func chainRefiners(refiners ...definitionRefiner) definitionRefiner {
	return func(root *ts.Node, lang *ts.Language, path string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
		var out map[uint32]definitionFix
		for _, fn := range refiners {
			for at, fix := range fn(root, lang, path, src, tags) {
				if out == nil {
					out = map[uint32]definitionFix{}
				}
				prev, ok := out[at]
				if !ok {
					out[at] = fix
					continue
				}
				prev.drop = prev.drop || fix.drop
				if fix.name != "" {
					prev.name = fix.name
				}
				if fix.kind != "" {
					prev.kind = fix.kind
				}
				if fix.owner != "" {
					prev.owner = fix.owner
				}
				if fix.endLine > 0 {
					prev.endLine, prev.endCol = fix.endLine, fix.endCol
				}
				prev.flags |= fix.flags
				out[at] = prev
			}
		}
		return out
	}
}
