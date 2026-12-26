package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// Starlark (Bazel's BUILD and .bzl files). What the index holds, see
// fixtures/langs/starlark/expected.tsv.
//
// The inferred query reads `def`, and calls. This adds the names a file's top level
// assigns, which is where a .bzl file declares most of what other files load:
//
//   - `X = rule(...)`, and repository_rule, module_extension, aspect, macro and
//     transition, name a function: a BUILD file calls it like one;
//   - `X = provider(...)` names a class;
//   - any other is a constant: a global cannot be assigned twice.
//
// Not definitions: a target (`cc_library(name = "core")`), the names of a tuple
// assignment, a local.
func init() {
	registerDefinitions("starlark", `
(module (expression_statement (assignment . (identifier) @name . "=") @definition.constant))
`, false)
	definitionRefiners["starlark"] = starlarkMade
}

// starlarkMade reads what a constant is from the call that makes it.
func starlarkMade(root *ts.Node, lang *ts.Language, _ string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	fixes := map[uint32]definitionFix{}
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if tag.Kind != "definition.constant" {
			continue
		}
		n := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if n == nil || n.Parent() == nil {
			continue
		}
		made := n.Parent().Child(n.Parent().ChildCount() - 1)
		if made == nil || made.Type(lang) != "call" || made.ChildCount() == 0 {
			continue
		}
		switch strings.TrimSpace(made.Child(0).Text(src)) {
		case "rule", "repository_rule", "module_extension", "aspect", "macro", "transition":
			fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.function"}
		case "provider":
			fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.class"}
		}
	}
	return fixes
}
