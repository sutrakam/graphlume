package indexer

import "sort"

// heuristicOnly names the languages GraphLume parses but has no compiler-grade
// indexer for. Nothing is installed or run for them and their relationships
// stay graded. An entry leaves this list only together with a real indexer, a
// pin, a digest and a fixture test.
//
// Evaluated 2026-12-10 against the latest upstream state:
//   - php: davidrjenni/scip-php, newest tag v0.0.2 (v0.0.1 before), no
//     published release at all, so no release asset, checksum or digest to pin.
//     Rejected: it can only be built from a tag.
//   - dart: scip-code/scip-dart, latest release 1.8.1 (2026-10-18,
//     https://github.com/scip-code/scip-dart/releases/tag/1.8.1). The release
//     has zero assets (no checksum, no digest); it is a pub.dev package that
//     needs a Dart SDK and a resolved pub get in the analysed project.
//     Rejected: nothing to verify, and it executes the project's toolchain.
//   - swift: no upstream scip-swift release exists; the only repositories are
//     unmaintained third-party forks with no release or digest. The
//     alternative (an LSIF dump from the toolchain's index store) needs a full
//     Xcode or SwiftPM build and has no published, pinnable converter.
//     Rejected.
//   - scala: scip-java read it through sbt in earlier releases; v0.14.1, the
//     one pinned, lists Java and Kotlin alone and has no sbt build tool
//     (docs/getting-started.md at that tag, read 2026-12-26).
var heuristicOnly = map[string]string{
	"php":   "PHP",
	"dart":  "Dart",
	"swift": "Swift",
	"scala": "Scala",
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
