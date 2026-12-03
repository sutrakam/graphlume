// Package engine holds the switches for behaviour that ships off for one
// release before it becomes the default (docs/rfc-review/README.md M18).
//
// The switch is process-wide because the code it gates (graph traversal,
// the LSP bridge, the SCIP importer, the tests capability) has no
// configuration of its own, and one process serves one repository's
// configuration. cli sets it once, after the configuration is loaded.
package engine

import "sync/atomic"

var edgeCorrectness atomic.Bool

// EdgeCorrectness reports whether engine.edge_correctness is on: SARIF and
// policy capped by confidence (C1), compiler locations mapped to a symbol by
// a heuristic stamped high rather than exact (C2), the stricter test
// predicate and medium floor (C3), and four-floor traversal provenance (C4).
func EdgeCorrectness() bool { return edgeCorrectness.Load() }

// SetEdgeCorrectness sets the switch for this process.
func SetEdgeCorrectness(on bool) { edgeCorrectness.Store(on) }

// SwapEdgeCorrectness sets the switch and returns a function that restores
// the previous value, for tests.
func SwapEdgeCorrectness(on bool) (restore func()) {
	prev := edgeCorrectness.Swap(on)
	return func() { edgeCorrectness.Store(prev) }
}
