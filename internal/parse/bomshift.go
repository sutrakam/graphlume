package parse

import (
	"bytes"
	"context"

	"github.com/sutrakam/graphlume/pkg/model"
)

// utf8Mark is the UTF-8 byte order mark.
var utf8Mark = []byte("\xEF\xBB\xBF")

// indentFromLineOne lists the grammars that read the indentation of the first
// line. A byte order mark is otherwise blanked in place to three spaces
// (langdetect.BlankBOM), which keeps every offset but indents line 1 by three
// columns: Nim then ended each proc at its signature, without its body, and
// YAML read a document as an error (audit 6.1 check 7). For these grammars
// the mark is moved instead (shiftBOM).
var indentFromLineOne = map[string]bool{"nim": true, "yaml": true}

// shiftBOM returns src with its leading byte order mark taken off the front
// and given back as three spaces at the end of line 1 (before its line
// break), so the line starts in
// column 0, the length is the same and every later line is where it was. A
// position the parse reports on line 1 is then three bytes left of the file's
// own; unshiftLineOne moves it back.
func shiftBOM(src []byte) []byte {
	n := len(utf8Mark)
	out := make([]byte, len(src))
	// The spaces go before the line's terminator, "\r\n" or "\n": after a CR
	// they would leave it alone, and a lone CR is read as a line break.
	end := bytes.IndexByte(src, '\n')
	if end < 0 {
		end = len(src)
	}
	if end > n && src[end-1] == '\r' {
		end--
	}
	copy(out, src[n:end])
	copy(out[end-n:end], "   ")
	copy(out[end:], src[end:])
	return out
}

// unshiftLineOne moves every position on line 1 right by the mark's length,
// back into the coordinates of the file as written.
func unshiftLineOne(res *Result) {
	if res == nil {
		return
	}
	n := len(utf8Mark)
	pos := func(p model.Position) model.Position {
		if p.Line == 1 {
			p.Col += n
		}
		return p
	}
	rng := func(r model.Range) model.Range { return model.Range{Start: pos(r.Start), End: pos(r.End)} }
	for i := range res.Symbols {
		res.Symbols[i].Range = rng(res.Symbols[i].Range)
	}
	for i := range res.References {
		res.References[i].Range = rng(res.References[i].Range)
		res.References[i].Value = pos(res.References[i].Value)
	}
	for i := range res.Imports {
		res.Imports[i].Range = rng(res.Imports[i].Range)
	}
}

// parseShiftedBOM is parseFile for a file of an indentFromLineOne grammar that
// starts with a byte order mark.
func (p *genericParser) parseShiftedBOM(ctx context.Context, path string, src []byte) (*Result, error) {
	res, err := p.parseFile(ctx, path, shiftBOM(src))
	if err != nil || res == nil {
		return res, err
	}
	unshiftLineOne(res)
	return res, nil
}
