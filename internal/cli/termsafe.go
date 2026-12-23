package cli

import (
	"crypto/rand"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

// Indexed text is printed to a terminal, and a terminal acts on control
// bytes: an escape sequence in a file name can set the window title, recolour
// or clear the screen, and a carriage return can overwrite what was printed.
// The walk refuses such file names (fs.SkipControlChar), but an index written
// before it did, or a name a parser took from a string, can still hold them.
// Every command's output and errors go through termGuard (below), which
// replaces them whatever printed them. termSafe and termSafeWriter clean a
// field or a table earlier, where a line's layout depends on it: a newline
// in a name would otherwise start a line of its own. JSON output needs
// neither: its encoder escapes them.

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

// GraphLume's own colour codes and the carriage return of a redrawn status
// line are the only control sequences a command's output may carry, and
// termGuard is what tells them from indexed text: they are written with
// escMark and crMark in place of ESC and CR, while the text they colour is
// written as it is. termGuard first replaces every control character in what
// it is given, then turns the marks into ESC and CR. A mark is drawn from the
// Unicode private use area at random when the process starts and is never
// printed, so neither a repository nor an index written before this process
// can hold it; an ESC that came from indexed text is replaced before any
// mark is turned into one.
var escMark, crMark = newTermMarks()

// termMarkRunes is how many random private-use runes make escMark: about
// 96 bits.
const termMarkRunes = 6

func newTermMarks() (esc, cr string) {
	var b strings.Builder
	var buf [2 * termMarkRunes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic("read random bytes for the terminal marks: " + err.Error())
	}
	for i := range termMarkRunes {
		// Supplementary Private Use Area-A: U+F0000 to U+FFFFD.
		n := rune(buf[2*i])<<8 | rune(buf[2*i+1])
		b.WriteRune(0xF0000 + n%0xFFFE)
	}
	esc = b.String()
	return esc, esc + "CR"
}

// termGuard is the writer every command's output and errors go through
// (newRoot installs it; Execute puts it under the highlighting writer). It
// keeps newlines and tabs, writes a CRLF ending as a newline, replaces every
// other control character, an invalid UTF-8 byte included, with U+FFFD, and
// then expands GraphLume's own marks. A write that ends inside a UTF-8
// sequence or inside a mark is held until the rest arrives, so a writer that
// splits text (bufio) cannot cut a mark in two; Flush writes what is held.
type termGuard struct {
	w       io.Writer
	pending []byte
}

// newTermGuard wraps w, or returns w when it is already guarded.
func newTermGuard(w io.Writer) io.Writer {
	switch t := w.(type) {
	case *termGuard:
		return w
	case ttyWriter:
		if _, ok := t.w.(*termGuard); ok {
			return w
		}
		return ttyWriter{f: t.f, w: &termGuard{w: t.w}}
	}
	return &termGuard{w: w}
}

// rawWriter is w without termGuard, for output that is not text for a
// person: the status line Claude Code draws, a wrapped command's own output.
func rawWriter(w io.Writer) io.Writer {
	switch t := w.(type) {
	case *termGuard:
		return t.w
	case ttyWriter:
		return t.f
	}
	return w
}

// Fd reports the descriptor of the file under the guard, so colorSupported
// and terminalWidth still see a terminal; ^0 when there is none.
func (g *termGuard) Fd() uintptr {
	if f, ok := g.w.(interface{ Fd() uintptr }); ok {
		return f.Fd()
	}
	return ^uintptr(0)
}

func (g *termGuard) Write(p []byte) (int, error) {
	data := p
	if len(g.pending) > 0 {
		data = append(g.pending, p...)
		g.pending = nil
	}
	keep := heldTail(data)
	if keep > 0 {
		g.pending = append([]byte(nil), data[len(data)-keep:]...)
		data = data[:len(data)-keep]
	}
	if len(data) > 0 {
		if _, err := io.WriteString(g.w, guardText(data)); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Flush writes what a write left held.
func (g *termGuard) Flush() error {
	if len(g.pending) == 0 {
		return nil
	}
	data := g.pending
	g.pending = nil
	_, err := io.WriteString(g.w, guardText(data))
	return err
}

// flushTermGuard flushes w when it is, or wraps, a termGuard.
func flushTermGuard(w io.Writer) {
	switch t := w.(type) {
	case *termGuard:
		_ = t.Flush()
	case ttyWriter:
		flushTermGuard(t.w)
	}
}

// heldTail is how many bytes at the end of p may be the start of something
// the next write completes: an unfinished UTF-8 sequence, or the beginning of
// a mark.
func heldTail(p []byte) int {
	// The beginning of a mark. crMark starts with escMark, so its prefixes
	// cover both, and a whole escMark followed by "C" is crMark's.
	for n := min(len(crMark)-1, len(p)); n > 0; n-- {
		if strings.HasPrefix(crMark, string(p[len(p)-n:])) {
			return n
		}
	}
	// An unfinished rune: at most utf8.UTFMax-1 bytes from a start byte.
	for i := 1; i < utf8.UTFMax && i <= len(p); i++ {
		c := p[len(p)-i]
		if c < utf8.RuneSelf {
			break
		}
		if utf8.RuneStart(c) {
			if !utf8.FullRune(p[len(p)-i:]) {
				return i
			}
			break
		}
	}
	return 0
}

// guardText replaces the control characters in p and expands the marks.
func guardText(p []byte) string {
	var b strings.Builder
	b.Grow(len(p) + 8)
	for i := 0; i < len(p); {
		r, size := utf8.DecodeRune(p[i:])
		switch {
		case r == utf8.RuneError && size <= 1:
			b.WriteString(termControlReplacement)
		case r == '\r' && i+1 < len(p) && p[i+1] == '\n':
			// A CRLF ending: the newline that follows ends the line.
		case r == '\n' || r == '\t' || !isTermControl(r):
			b.Write(p[i : i+size])
		default:
			b.WriteString(termControlReplacement)
		}
		i += size
	}
	s := b.String()
	if strings.Contains(s, escMark) {
		s = strings.ReplaceAll(s, crMark, "\r")
		s = strings.ReplaceAll(s, escMark, "\x1b")
	}
	return s
}

// guardCommandOutput puts cmd's output and error writers, and the root's,
// under termGuard.
func guardCommandOutput(cmd *cobra.Command) {
	out := newTermGuard(cmd.OutOrStdout())
	errOut := newTermGuard(cmd.ErrOrStderr())
	cmd.Root().SetOut(out)
	cmd.Root().SetErr(errOut)
	cmd.SetOut(out)
	cmd.SetErr(errOut)
}
