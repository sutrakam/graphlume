package parse

import (
	ts "github.com/odvcencio/gotreesitter"
)

// Rego, the policy language of Open Policy Agent. What the index holds, see
// fixtures/langs/rego/expected.tsv:
//
//   - the package is a package, named by all of its path;
//   - a rule is a function: one with parameters (`is_admin(user) if { ... }`),
//     one that holds under a condition (`allow if { ... }`), and one that adds
//     to a set or an object (`deny contains msg if { ... }`, `port[x] { ... }`).
//     A rule written in several bodies is one function when they follow each
//     other;
//   - a rule that only gives a value (`max := 5`) is a constant. So is
//     `default allow := false`, unless the rule itself follows it.
//
// A call is a name before a parenthesis, also of another package
// (`data.lib.is_admin(user)`). Rules read as values (`allow`) are not calls.
func init() {
	registerDefinitions("rego", `
(module (package) . (ref) @name @definition.package)
(rule (rule_head . (var) @name)) @definition.function
(expr_call func_name: (fn_name (var) @name .)) @reference.call
`, true)
	registerClauseMerge("rego", nil)
	definitionRefiners["rego"] = regoRules
}

// regoRules makes a rule that only gives a value a constant, and drops the
// default of a rule that is written out in the same file.
func regoRules(root *ts.Node, lang *ts.Language, _ string, _ []byte, tags []ts.Tag) map[uint32]definitionFix {
	fixes := map[uint32]definitionFix{}
	written := map[string]bool{}
	byRange := newDescIndex(root)
	var defaults []ts.Tag
	for _, tag := range tags {
		if tag.Kind != "definition.function" {
			continue
		}
		name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if name == nil || name.Parent() == nil || name.Parent().Parent() == nil {
			continue
		}
		head, rule := name.Parent(), name.Parent().Parent()
		if firstChildOfType(rule, lang, "default") != nil {
			defaults = append(defaults, tag)
			continue
		}
		written[tag.Name] = true
		body := firstChildOfType(rule, lang, "rule_body")
		if firstChildOfType(head, lang, "open_paren") == nil && firstChildOfType(head, lang, "contains") == nil &&
			firstChildOfType(head, lang, "open_bracket") == nil && (body == nil || firstChildOfType(body, lang, "open_curly") == nil) {
			fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.constant"}
		}
	}
	for _, tag := range defaults {
		fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.constant", drop: written[tag.Name]}
	}
	return fixes
}
