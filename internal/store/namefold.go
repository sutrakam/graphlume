package store

import (
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// FoldName turns a symbol name into the form fuzzy matching compares:
// Unicode NFC, then Unicode case folding, so "STRASSE" meets "straße",
// "ΟΔΟΣ" meets "οδος" and the Turkish dotted and dotless I meet the plain one.
//
// The index stores FoldName(name) beside every name (symbols.name_fold) and a
// query is folded the same way, so both sides of a comparison agree on
// spelling. The folded form is for matching only; it is never shown.
//
// It lives in the store because it defines a stored column: the migration that
// fills name_fold and the registry that writes and queries it must agree, and
// the registry may depend on the store but on nothing above it.
//
// Turkish dotted capital İ (which folds to i plus a combining dot above) and
// dotless ı fold to a plain i, so a name spelled either way is found by the
// ASCII spelling a keyboard without Turkish letters produces.
func FoldName(name string) string {
	if name == "" {
		return ""
	}
	// cases.Fold has state; a fresh one per call keeps FoldName safe to call from
	// any goroutine.
	f := cases.Fold().String(norm.NFC.String(name))
	f = strings.ReplaceAll(f, "ı", "i")
	f = strings.ReplaceAll(f, "i̇", "i")
	return norm.NFC.String(f)
}
