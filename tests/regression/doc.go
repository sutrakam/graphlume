// Package regression holds the gate that catches silent regression: indexing
// time that grows faster than the tree, a fixed question whose answer drifts or
// goes empty, a framework the docs claim with no fixture proving it, an answer
// the December 2026 audit found wrong, an answer or a command that costs far
// more than it did, and an index of the last release this build cannot use. scripts/regression/gate.sh runs it.
//
// No test here calls a model or leaves its temp directory.
package regression
