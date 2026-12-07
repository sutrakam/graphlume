package cli

import (
	"io"
	"strings"
)

// Indexed text is printed to a terminal, and a terminal acts on control
// bytes: an escape sequence in a file name can set the window title, recolour
// or clear the screen, and a carriage return can overwrite what was printed.
// The walk refuses such file names (fs.SkipControlChar), but an index written
// before it did, or a name a parser took from a string, can still hold them.
// Human output that prints indexed paths and names goes through termSafe or
// termSafeWriter. JSON output needs neither: its encoder escapes them.

// termControlReplacement stands where a control character was.
const termControlReplacement = "�"

// isTermControl reports whether a terminal would act on r: a C0 control,
// DEL or a C1 control.
func isTermControl(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f)
}

// termSafe is s with every control character, tab and newline included,
// replaced by U+FFFD: one field, printed on one line.
func termSafe(s string) string {
	if strings.IndexFunc(s, isTermControl) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		if isTermControl(r) {
			b.WriteString(termControlReplacement)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// termSafeWriter passes text to w with newlines and tabs kept, a CRLF ending
// written as a newline, and every other control character replaced by U+FFFD.
// For a command's human output as a whole, where the lines and the table
// columns are the command's own and only the fields came from the index.
// Each Write is cleaned on its own; fmt and tabwriter write whole fields.
func termSafeWriter(w io.Writer) io.Writer { return termSafeW{w} }

type termSafeW struct{ w io.Writer }

func (t termSafeW) Write(p []byte) (int, error) {
	s := string(p)
	if strings.IndexFunc(s, func(r rune) bool { return r != '\n' && r != '\t' && isTermControl(r) }) < 0 {
		return t.w.Write(p)
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i, r := range s {
		switch {
		case r == '\r' && i+1 < len(s) && s[i+1] == '\n':
			// A CRLF ending: the newline that follows ends the line.
		case r == '\n' || r == '\t' || !isTermControl(r):
			b.WriteRune(r)
		default:
			b.WriteString(termControlReplacement)
		}
	}
	if _, err := io.WriteString(t.w, b.String()); err != nil {
		return 0, err
	}
	return len(p), nil
}
