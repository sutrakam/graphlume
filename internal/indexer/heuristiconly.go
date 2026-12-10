package indexer

import "sort"

// heuristicOnly names the languages GraphLume parses but has no compiler-grade
// indexer for. Each is here because no upstream indexer with a pinned release
// and a published digest was available when the question was last settled, so
// nothing is installed or run for them and their relationships stay graded.
// An entry leaves this list only together with a real indexer, a pin, a digest
// and a fixture test.
var heuristicOnly = map[string]string{
	"php":   "PHP",
	"dart":  "Dart",
	"swift": "Swift",
}

// IsHeuristicOnly reports whether lang (a parser language name) has no
// compiler-backed indexer, so every relationship in it is heuristic.
func IsHeuristicOnly(lang string) bool {
	_, ok := heuristicOnly[lang]
	return ok
}

// HeuristicOnlyLanguages lists those languages, sorted.
func HeuristicOnlyLanguages() []string {
	out := make([]string, 0, len(heuristicOnly))
	for l := range heuristicOnly {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// HeuristicOnlyDisplay is the human name of a heuristic-only language.
func HeuristicOnlyDisplay(lang string) string { return heuristicOnly[lang] }
