package extractver

import _ "embed" // the golden is the build's extractor identity

// sourcesGolden is the guard golden: the SHA-256 over every extractor source
// file and the grammar pin in go.mod, then Describe(). It is computed when the
// sources change (GRAPHLUME_UPDATE_EXTRACTVER=1 go test ./internal/extractver/)
// and TestVersionsMoveWithTheExtractors fails until it matches them, so a
// build that passes its tests embeds the hash of the extractors it was built
// from.
//
//go:embed sources.golden
var sourcesGolden string

// BuildIdentity names what this build's extractors are: the hash of their
// sources and grammar pin, and the per-language versions. Two builds of the
// same extractor sources report the same identity whatever else differs
// between them, and any extractor change reports a new one. Caches of
// extraction results (internal/parsecache) key on it, so they need no hand
// bump when an extractor changes.
func BuildIdentity() string { return sourcesGolden + probeSalt }
