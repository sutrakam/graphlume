package security

// RedactSymbolText is what every write path applies to a symbol's signature
// and doc comment before the row is stored.
//
// A signature keeps default values (`def connect(key="AKIA...")`) and a doc
// comment can quote a configuration line, so both carry credentials as
// readily as file text does. files_fts is redacted on write (RedactFile in the
// sink); without this the same credential sat beside it in symbols.signature
// and was served by every tool that prints a signature. The placeholder is
// Redact's own, so a redaction is visible, never a silent drop.
func RedactSymbolText(s string) string {
	if s == "" {
		return s
	}
	out, _ := Redact(s)
	return out
}
