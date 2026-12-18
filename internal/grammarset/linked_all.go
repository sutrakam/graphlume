//go:build !(grammar_subset && gotreesitter_no_copyleft)

package grammarset

// Linked is false in a build made without the tags scripts/grammar-tags.sh
// prints. gotreesitter then embeds every grammar table it carries, the four
// excluded ones among them; this package still never returns them. Such a
// binary is for development and must not be distributed.
const Linked = false
