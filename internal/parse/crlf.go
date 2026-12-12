package parse

// blankCRBeforeLF turns the carriage return of every "\r\n" into a space, byte
// for byte, for a grammar whose scanner reads "\r" as text rather than as part
// of a line break. Same length and same line feeds, so every offset, line and
// column the index stores stays valid; the only change a reader could see is
// a space at the end of a line, which no declaration's name contains.
//
// F# and ReScript need it (audit 6.1 check 7). Both grammars lay out their
// declarations by line, and a CR before each LF ends the line one byte late:
// the F# fixture written with CRLF lost 21 of its 55 definitions, starting
// with the namespace, and the ReScript one kept 4 of 29. The rewrite is not
// made for every language: a backslash before "\r\n" continues a line in C,
// shell and others, and a space between them would end it.
func blankCRBeforeLF(src []byte) []byte {
	var out []byte
	for i := 0; i+1 < len(src); i++ {
		if src[i] != '\r' || src[i+1] != '\n' {
			continue
		}
		if out == nil {
			out = append([]byte(nil), src...)
		}
		out[i] = ' '
	}
	if out == nil {
		return src
	}
	return out
}
