package graph

// Confidence as a traversal cost, not merely a filter.
//
// Filtering is binary: an edge is in or out. That is the wrong shape for
// "reachable, but through a chain of guesses". A three-hop path of compiler-
// proven calls is better evidence than a two-hop path of name matches, and an
// unweighted BFS cannot say so — it ranks by hop count and the guesses win.
//
// The weights are deliberately coarse and deliberately super-linear. They are
// not calibrated probabilities and must not be presented as any: they encode
// one ordering decision, that two low-confidence hops are worse evidence than
// three proven ones, which the tests pin.
//
// Traverse searches cheapest route first (search.go), so the MaxNodes cap
// keeps the cheapest nodes and a chain of proofs is never dropped behind a
// shorter chain of guesses.

import "github.com/satyendrakumarsingh/graphlume/pkg/model"

// Edge costs in arbitrary units. An exact edge costs one unit — the same as a
// plain hop — so a fully proven walk behaves exactly like the unweighted BFS
// it replaces, and nothing about existing all-exact results changes.
const (
	costExact  = 1
	costHigh   = 2
	costMedium = 5
	costLow    = 13
)

// EdgeCost returns the traversal cost of crossing one edge of this confidence.
//
// An unset or unrecognised confidence costs as much as low. Treating unknown
// provenance as proven is the failure this guards: a new edge kind that forgets
// to set confidence would otherwise silently become the cheapest path in the
// graph.
func EdgeCost(c model.Confidence) int {
	switch c {
	case model.ConfidenceExact:
		return costExact
	case model.ConfidenceHigh:
		return costHigh
	case model.ConfidenceMedium:
		return costMedium
	default:
		// Covers ConfidenceLow, the empty value and anything unrecognised.
		return costLow
	}
}

// PathCost sums the cost of a walk. Zero edges cost zero.
func PathCost(confs []model.Confidence) int {
	total := 0
	for _, c := range confs {
		total += EdgeCost(c)
	}
	return total
}
