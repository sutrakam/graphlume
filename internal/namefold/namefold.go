// Package namefold turns a symbol name into the form fuzzy matching compares:
// Unicode NFC, then Unicode case folding, so "STRASSE" meets "straße",
// "ΟΔΟΣ" meets "οδος" and the Turkish dotted and dotless I meet the plain one.
//
// The index stores Fold(name) beside every name (symbols.name_fold) and a query
// is folded the same way, so both sides of a comparison agree on spelling. The
// folded form is for matching only; it is never shown.
package namefold

import (
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Fold returns name in NFC, case folded. Turkish dotted capital İ (which folds
// to i plus a combining dot above) and dotless ı fold to a plain i, so a name
// spelled either way is found by the ASCII spelling a keyboard without Turkish
// letters produces.
func Fold(name string) string {
	if name == "" {
		return ""
	}
	// cases.Fold has state; a fresh one per call keeps Fold safe to call from
	// any goroutine.
	f := cases.Fold().String(norm.NFC.String(name))
	f = strings.ReplaceAll(f, "ı", "i")
	f = strings.ReplaceAll(f, "i̇", "i")
	return norm.NFC.String(f)
}
