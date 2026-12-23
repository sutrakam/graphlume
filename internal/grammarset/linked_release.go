//go:build grammar_subset && gotreesitter_no_copyleft

package grammarset

// Linked is true in a build made with the tags scripts/grammar-tags.sh prints:
// the binary holds the grammars grammars.tsv lists and no other.
const Linked = true
