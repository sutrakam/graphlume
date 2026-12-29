package parse

import (
	"bytes"
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// Squirrel. What the index holds, see fixtures/langs/squirrel/expected.tsv.
//
//   - class and enum are classes, an enum's members and a `const` constants;
//   - a function in a class body, its constructor, and one defined through a class
//     (`function Point::area()`) are methods, any other function a function;
//   - `x = 0` in a class body is a field;
//   - a slot made in the root table, `f <- function() { }` or `count <- 0` at the top
//     of the script, is a function or a variable: it is how a global is declared.
//
// `class Point extends Base` is an EXTENDS of Base, and `extends geo.Base` of the Base
// in geo. Not definitions: a `local`.
//
// The grammar cannot read `static function`, `local function` or a base with a dot
// in it, and loses the class around them. squirrelReadable overwrites those.
func init() {
	registerDefinitions("squirrel", `
(class_declaration "class" . (identifier) @name) @definition.class
(enum_declaration "enum" . (identifier) @name) @definition.class
(enum_declaration "{" (identifier) @name @definition.constant)
(const_declaration "const" . (identifier) @name) @definition.constant

(function_declaration (identifier) @name . "(") @definition.function
(member_declaration (function_declaration (identifier) @name . "(") @definition.method)
(member_declaration "constructor" @name) @definition.method
(member_declaration (identifier) @name . "=") @definition.field

(script (update_expression . (identifier) @name . "<-") @definition.variable)

(class_declaration "extends" . (identifier) @name @reference.extends)
(call_expression . (identifier) @name) @reference.call
`, true)
	registerReadable("squirrel", squirrelReadable)
	tagAdjusters["squirrel"] = squirrelBases
	definitionRefiners["squirrel"] = squirrelOwners
}

// squirrelReadable overwrites `static` and `local` before `function`, and the dots
// of a base class's name.
func squirrelReadable(src []byte) []byte {
	out := bytes.Clone(src)
	cLikeCode(src, true, func(start, end int) {
		switch string(src[start:end]) {
		case "static", "local":
			if nextWord(src, end) == "function" {
				blankKeepingLines(out[start:end])
			}
		case "extends":
			i := end
			for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
				i++
			}
			if i == end {
				return // a name of that spelling
			}
			for ; i+1 < len(src) && (isIdentByte(src[i]) || src[i] == '.' && isIdentStart(src[i+1])); i++ {
				if src[i] == '.' {
					out[i] = '_'
				}
			}
		}
	})
	return out
}

// squirrelBases names a base written with a dot by its last part. The part before
// it is then the reference's qualifier (supertypeQualifier).
func squirrelBases(_ []byte, tags []ts.Tag) []ts.Tag {
	for i := range tags {
		if dot := strings.LastIndexByte(tags[i].Name, '.'); dot >= 0 && tags[i].Kind == "reference.extends" {
			tags[i].Name = tags[i].Name[dot+1:]
			tags[i].NameRange.StartByte += clampU32(dot + 1)
			tags[i].NameRange.StartPoint.Column += clampU32(dot + 1)
		}
	}
	return tags
}

// squirrelOwners qualifies a member by its class or enum, and a function defined
// through a class by the names written before its own. A slot given a function is
// a function.
func squirrelOwners(root *ts.Node, lang *ts.Language, filePath string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	fixes := ownersBy(map[string]string{"class_declaration": "identifier", "enum_declaration": "identifier"})(root, lang, filePath, src, tags)
	if fixes == nil {
		fixes = map[uint32]definitionFix{}
	}
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if tag.Kind != "definition.function" && tag.Kind != "definition.variable" {
			continue
		}
		n := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if n == nil || n.Parent() == nil {
			continue
		}
		if tag.Kind == "definition.variable" {
			if value := n.Parent().Child(2); value != nil && (value.Type(lang) == "anonymous_function" || value.Type(lang) == "lambda_expression") {
				fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.function"}
			}
			continue
		}
		if n.Parent().Type(lang) != "function_declaration" {
			continue
		}
		var owner []string
		for _, c := range n.Parent().Children() {
			if c.StartByte() >= tag.NameRange.StartByte {
				break
			}
			if c.Type(lang) == "identifier" {
				owner = append(owner, c.Text(src))
			}
		}
		if len(owner) > 0 {
			fixes[tag.NameRange.StartByte] = definitionFix{owner: strings.Join(owner, "."), kind: "definition.method"}
		}
	}
	return fixes
}
