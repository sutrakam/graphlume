package parse

import (
	"github.com/sutrakam/graphlume/internal/relazy"
	"path"
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// Crystal. What the index holds, see fixtures/langs/crystal/expected.tsv.
//
// The inferred query names a method after the last identifier of its body as
// well as its own name (`def total ... helper(1) ... end` was two methods), and
// qualifies nothing. It is replaced.
//
//   - class, struct and enum are classes, module a module, `alias X = T` a
//     type_alias, and a constant (`MAX = 10`) a constant. A name written with a
//     namespace (`class Shop::Cart`) is the last segment, and the rest is what
//     it is a member of;
//   - `def` is a method in the body of a class, struct, module or enum (`def self.f`
//     included, and an operator is named by its symbol) and a function anywhere
//     else; `abstract def` is a method;
//   - `@items : T` in a class body is a field.
//
// Not definitions: `getter`, `property` and `setter` (macro calls that generate
// methods), a macro, a lib or a fun, a local variable, a block parameter, a `def`
// inside another. Macros are taken out before the parse (mask_crystal.go).
//
// The runtime analyses each pattern against the grammar the first time a query
// runs, and for this grammar a `def` pattern inside a container, or one that goes
// through `self`, takes from half a second to two. So the query says only what a
// `def` is, crystalSelfMethods adds the `def self.f` from the tree, and
// crystalMembers reads from the tree which are methods.
//
// Types and modules are open and global by name (`class Cart` in two files is
// one class), so a definition is qualified by the namespaces around it
// (`Shop.Cart.total`, see ownersBy) and a call finds a type by its name from any
// file. `require "./x"` and `require "x"` order what a program compiles and are read
// as imports (crystalImport), which is what makes one file's definitions known to
// another; the standard library (`require "json"`) names no file here.
//
// Calls: `f(x)`, `x.f(y)`, `A::B.f(x)` and `A.new(x)`; a call made without
// parentheses (`puts "a"`) is one when it has arguments. A call with neither
// (`items.size`) is a `call` node as well, and so is `x.f` with no arguments.
func init() {
	registerDefinitions("crystal", crystalDefinitions+crystalCalls, true)
	registerNameFix("crystal", func(name string) string {
		if i := strings.LastIndex(name, "::"); i >= 0 {
			return name[i+2:]
		}
		return name
	})
	registerImportFix("crystal", crystalImport)
	registerReadable("crystal", crystalWithoutMacros)
	tagAdjusters["crystal"] = crystalWrittenNames
	treeTagAdders["crystal"] = crystalSelfMethods
	definitionRefiners["crystal"] = crystalMembers
}

// crystalContainers are the types and modules a definition is a member of, and
// the child of each that names it.
var crystalContainers = map[string]string{
	"class_def": "constant", "struct_def": "constant", "module_def": "constant", "enum_def": "constant",
}

// crystalSelfMethods adds the methods written `def self.name`.
func crystalSelfMethods(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	stack := []*ts.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		kids := n.Children()
		if n.Type(lang) == "method_def" {
			for i := 0; i+2 < len(kids); i++ {
				if kids[i].Type(lang) == "def" {
					continue
				}
				if name := kids[i+2]; kids[i].Type(lang) == "self" && kids[i+1].Type(lang) == "." && name.Type(lang) == "identifier" {
					tags = append(tags, ts.Tag{Kind: "definition.function", Name: name.Text(src), Range: n.Range(), NameRange: name.Range()})
				}
				if kids[i].IsNamed() {
					break
				}
			}
		}
		for _, k := range kids {
			if k != nil && k.ChildCount() > 0 {
				stack = append(stack, k)
			}
		}
	}
	return tags
}

// crystalMembers qualifies every definition by the types and modules around it,
// makes a `def` in one a method, and drops a `def` and an `@x : T` that is
// inside another `def`, and an `@x : T` that is in no class or struct.
func crystalMembers(root *ts.Node, lang *ts.Language, filePath string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	fixes := ownersBy(crystalContainers)(root, lang, filePath, src, tags)
	if fixes == nil {
		fixes = map[uint32]definitionFix{}
	}
	byRange := newDescIndex(root)
	for _, tag := range tags {
		at := tag.NameRange.StartByte
		fix := fixes[at]
		if strings.Contains(fix.owner, "{") {
			fixes[at] = definitionFix{drop: true}
			continue
		}
		field := tag.Kind == "definition.field"
		if !field && tag.Kind != "definition.function" {
			continue
		}
		def := byRange.named(at, tag.NameRange.EndByte)
		for def != nil && def.Type(lang) != "method_def" && def.Type(lang) != "type_declaration" {
			def = def.Parent()
		}
		if def == nil {
			continue
		}
		around := def.Parent()
		in := ""
		if around != nil {
			in = around.Type(lang)
		}
		switch {
		case field:
			fix.drop = in != "class_def" && in != "struct_def"
		case crystalContainers[in] != "":
			fix.kind = "definition.method"
		default:
			for p := around; p != nil; p = p.Parent() {
				if p.Type(lang) == "method_def" {
					fix.drop = true
				}
			}
		}
		fixes[at] = fix
	}
	return fixes
}

const crystalDefinitions = `
(annotation_def "annotation" . (constant) @name) @definition.interface
(class_def "class" . (constant) @name) @definition.class
(struct_def "struct" . (constant) @name) @definition.class
(enum_def "enum" . (constant) @name) @definition.class
(module_def "module" . (constant) @name) @definition.module
(alias "alias" . (constant) @name) @definition.type_alias
(const_assign . (constant) @name) @definition.constant

(method_def "def" . (identifier) @name) @definition.function
(method_def "def" . (operator) @name) @definition.function
(abstract_method_def "def" . (identifier) @name) @definition.method
(type_declaration . (instance_var) @name) @definition.field
`

const crystalCalls = `
(call "." . (identifier) @name) @reference.call
(call . (identifier) @name . [(argument_list) (block)]) @reference.call
`

// crystalImport turns a `require` into a row.
//
//	require "./money"          src/money                      the file, relative to this one
//	require "../lib/util"      lib/util                       likewise, cleaned
//	require "./shop/*"         src/shop/*                     every file of the directory
//	require "./shop/**"        src/shop/**                    every file beneath it
//	require "shop/util"        shop/util                      a shard, or a file under src/
//	require "json"             json                           the standard library: no file here
//
// The path of a relative one is the repository path of the file it names, without
// extension. A path that is not relative is kept as written: the resolver finds
// it as `src/shop/util`, `lib/*/src/shop/util` or a file ending that way.
func crystalImport(filePath string, imp Import) []Import {
	m := crystalRequire.FindStringSubmatch(strings.TrimSpace(imp.Path))
	if m == nil {
		return nil
	}
	target := strings.TrimSuffix(m[1], ".cr")
	if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") {
		target = path.Join(path.Dir(filePath), target)
		if target == "" || target == "." || strings.HasPrefix(target, "..") {
			return nil
		}
	} else {
		target = path.Clean(target)
	}
	imp.Path, imp.Alias = target, ""
	return []Import{imp}
}

var crystalRequire = relazy.New(`^require\s+"([^"]+)"`)
