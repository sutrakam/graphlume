// Package compat classifies what a change does to the code's consumers.
//
// Given the same repository at a base revision and at the head, it reports each
// difference in a contract other code depends on as BREAKING, RISKY or SAFE,
// and names the readers (symbols that still call, read or reference the
// changed thing) found in the head. The contracts are protobuf messages and
// services, SQL schemas, HTTP routes, and the exported Go, TypeScript and Java
// signatures the index holds.
//
// The package is pure: it takes two Sides, plain data the caller assembled, and
// reads no file and runs no program. Rules are per kind, one file each, and
// every rule states the reason it fired so a reviewer can disagree with it.
//
// HONEST LIMIT: readers come from the index, which sees callers in this
// repository only. A route or an exported symbol with no readers here may still
// have consumers elsewhere, so removing one is BREAKING for a route and RISKY
// for a symbol, never SAFE.
package compat
