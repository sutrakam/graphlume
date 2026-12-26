package parse

// Fish. What the index holds, see fixtures/langs/fish/expected.tsv: a function
// is a function wherever it is written. A variable (`set -g x 1`), an alias and
// an abbreviation are not definitions.
//
// A call is a command whose name is a plain word, as in Bash: `greet ann`, one
// of a pipeline, one behind `and`, `or` and `not`, and one in a command
// substitution. A path (`./x.sh`) and a variable (`$cmd`) name no function.
// Which words are the shell's own is the resolver's to say (corefunctions.go).
func init() {
	registerDefinitions("fish", `
(function_definition name: (word) @name) @definition.function
(command name: (word) @name (#not-match? @name "[/.$]")) @reference.call
`, true)
}
