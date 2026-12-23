package pkgdocmissing // want

import "strings"

// Package pkgdocmissing says what it owns, but sits after the imports, so it
// documents nothing.

// Upper upper-cases s.
func Upper(s string) string { return strings.ToUpper(s) }
