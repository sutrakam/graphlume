package infer

import (
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Rust: one name implemented several times for one type
//
// A Rust type has one inherent method of a name in most code, and as many as
// its traits give it: `impl From<&[u8]> for Bytes`, `impl From<Vec<u8>> for
// Bytes`, `impl PartialOrd<str> for Bytes`. They are different functions, and
// taking the first was wrong for 55 of the 1,126 `high` edges rust-analyzer
// could judge on bytes, 46 of them calls of `from`.
//
// The argument count seldom tells them apart, and the argument's type does.
// Where the source shows it (parse/lang_rust_args.go) and it is the parameter
// type of exactly one of them, that one is the callee: the language does not
// let two impls of one trait accept one type. Otherwise the choice is recorded
// as one, as for every language with overloads.

// byRustArguments picks among declarations the argument count allows. ok is
// false where the arguments do not decide.
func byRustArguments(ref registry.Reference, allowed []registry.SymbolIndexEntry) (registry.SymbolIndexEntry, bool) {
	if len(allowed) < 2 || allowed[0].Language != "rust" {
		return registry.SymbolIndexEntry{}, false
	}
	var open []registry.SymbolIndexEntry
	for _, s := range allowed {
		if !model.RustArgumentsRuleOut(ref.TypeArgs, s.RustParams) {
			open = append(open, s)
		}
	}
	switch {
	case len(open) == 1 && model.RustArgumentsSelect(ref.TypeArgs, open[0].RustParams):
		return open[0], true
	case len(open) > 1 && rustTwins(open):
		// Not overloads: capConditionalTwins says what is open about them.
		return earliest(open), true
	}
	return registry.SymbolIndexEntry{}, false
}

// rustTwins reports definitions capConditionalTwins holds at medium: the ones
// a #[cfg] chooses between, or one impl for a type and one for a reference to
// it.
func rustTwins(group []registry.SymbolIndexEntry) bool {
	conditional := true
	for _, s := range group {
		if s.FQN != group[0].FQN {
			return false
		}
		conditional = conditional && s.Conditional
	}
	return conditional || len(group) == 2 && group[0].RefImpl != group[1].RefImpl
}

// otherRustImpls is the members of the call's name that impl blocks in other
// files give the type a group was found on: `impl From<Bytes> for BytesMut` is
// written beside Bytes. A file that defines a type of the same name means that
// one.
func (c call) otherRustImpls(t typeRef, group []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	if c.spec.Name != "rust" || t.qual == "" {
		return nil
	}
	in := map[int64]bool{}
	for _, s := range group {
		in[s.ID] = true
	}
	var others []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if !in[s.ID] && isCallableKind(s.Kind) && ownerQual(s) == t.qual {
			others = append(others, s)
		}
	}
	return c.notOfNamesake(t, others)
}
