// Package regression holds the gate that catches three kinds of silent
// regression: indexing time that grows faster than the tree, a fixed question
// whose answer drifts or goes empty, and a framework the docs claim with no
// fixture proving it. scripts/regression/gate.sh runs it.
//
// No test here calls a model or leaves its temp directory.
package regression
