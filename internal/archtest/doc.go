// Package archtest holds static invariant checks over GraphLume's own source.
// Its tests load the module with golang.org/x/tools/go/packages, type-check
// it, and walk the syntax for calls and literals that break a rule. Each rule
// is also run on a fixture under testdata/ that plants a violation, so a rule
// that stops matching anything fails its own test.
//
// The package has no non-test code beyond this comment.
package archtest
