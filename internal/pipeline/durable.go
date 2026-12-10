package pipeline

import (
	"github.com/satyendrakumarsingh/graphlume/internal/search"
)

// durable reports whether a changed file takes the coarse (v1) selection
// under engine v2: vendored code, or a file whose header says a tool
// generated it. Such files change in bulk and rarely, and generators reorder
// declarations freely, so hashing and per-scope counting cost more there than
// they save.
func durable(facts FileFacts) bool {
	return facts.Marked || search.VendoredPath(facts.File.Path) || facts.Analysis.Generated.Generated()
}
