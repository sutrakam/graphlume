package edit

import (
	"bytes"
	"errors"
	"strings"
	"unicode/utf8"
)

// ErrNotText: a file the line-based editors will not rewrite, because the
// text they insert could not be written in the file's own form. A file that
// is not UTF-8 would get UTF-8 text in another encoding; a file whose lines
// end both in CRLF and in LF has no one line ending to give new lines.
var ErrNotText = errors.New("edit: not plain UTF-8 text with one line ending")

// Text is a file's content as the line-based editors see it: UTF-8, no byte
// order mark, every line ended by "\n". Bytes turns an edited view back into
// the file's own form, so the bytes outside the edit are the bytes that were
// read, and the inserted text takes the file's line ending, BOM and final
// newline state (audit 14).
type Text struct {
	View     string
	bom      bool
	crlf     bool
	finalEOL bool
}

var utf8BOM = []byte("\xEF\xBB\xBF")

// NewText reads src as Text, or refuses it with ErrNotText.
func NewText(src []byte) (Text, error) {
	t := Text{}
	if bytes.HasPrefix(src, utf8BOM) {
		t.bom, src = true, src[len(utf8BOM):]
	}
	if !utf8.Valid(src) {
		return Text{}, errors.Join(ErrNotText, errors.New("the file is not UTF-8; edit it by hand so its encoding is kept"))
	}
	lf, crlf := bytes.Count(src, []byte("\n")), bytes.Count(src, []byte("\r\n"))
	if crlf > 0 && crlf != lf {
		return Text{}, errors.Join(ErrNotText, errors.New("the file's lines end both in CRLF and in LF; edit it by hand"))
	}
	t.crlf = crlf > 0
	t.finalEOL = bytes.HasSuffix(src, []byte("\n"))
	t.View = string(src)
	if t.crlf {
		t.View = strings.ReplaceAll(t.View, "\r\n", "\n")
	}
	return t, nil
}

// LF gives inserted text "\n" line endings, whatever it arrived with, so
// Bytes can give it the file's own.
func LF(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// Bytes is view, an edit of t.View, in the file's own form: its line ending,
// its BOM, and its final newline state.
func (t Text) Bytes(view string) []byte {
	if view != "" {
		ends := strings.HasSuffix(view, "\n")
		switch {
		case t.finalEOL && !ends:
			view += "\n"
		case !t.finalEOL && ends:
			view = strings.TrimRight(view, "\n")
		}
	}
	if t.crlf {
		view = strings.ReplaceAll(view, "\n", "\r\n")
	}
	if t.bom {
		return append(append([]byte(nil), utf8BOM...), view...)
	}
	return []byte(view)
}
