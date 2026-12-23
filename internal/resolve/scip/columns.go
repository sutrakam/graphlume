package scip

import (
	"math"
	"unicode/utf8"

	scippb "github.com/scip-code/scip/bindings/go/scip"
)

// columnMap turns one document's UTF-16 or UTF-32 columns into the byte
// columns model.Position.Col promises, from the text GraphLume indexed for the
// file (Options.Text). Only lines holding a non-ASCII byte are converted; on
// an ASCII line every encoding counts the same. A nil map converts nothing.
type columnMap struct {
	text   string
	starts []int  // byte offset each line begins at
	wide   []bool // whether the line holds a non-ASCII byte
	utf16  bool   // UTF-16 units; false is UTF-32 (one unit per code point)
	// unsure is set when a position could not be mapped against this text:
	// a column on a line past the end of the text, or any position in a text
	// holding a carriage return that does not end in a line feed, where the
	// indexer's line numbering may not match this one. Such a document is
	// counted in Stats.ColumnsUnconverted rather than ColumnsConverted.
	unsure bool
}

// newColumnMap returns the map for text, or nil when text is all ASCII.
func newColumnMap(enc scippb.PositionEncoding, text string) *columnMap {
	m := &columnMap{text: text, starts: []int{0}, wide: []bool{false},
		utf16: enc == scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart}
	anyWide := false
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '\n':
			m.starts = append(m.starts, i+1)
			m.wide = append(m.wide, false)
		case c == '\r' && (i+1 == len(text) || text[i+1] != '\n'):
			m.unsure = true
		case c >= utf8.RuneSelf:
			m.wide[len(m.wide)-1] = true
			anyWide = true
		}
	}
	if !anyWide {
		return nil
	}
	return m
}

// byteCol is col (in the document's units) on 0-based line, in bytes. A
// column inside a surrogate pair moves to the next character; one past the
// end of the line keeps its excess, so ranges stay ordered.
func (m *columnMap) byteCol(line, col int32) int32 {
	if m == nil || col <= 0 || line < 0 {
		return col
	}
	if int(line) >= len(m.starts) {
		m.unsure = true
		return col
	}
	if !m.wide[line] {
		return col
	}
	start, end := m.starts[line], len(m.text)
	if int(line)+1 < len(m.starts) {
		end = m.starts[line+1] - 1
	}
	s := m.text[start:end]
	// Counted in int64: col may be near math.MaxInt32, and adding the excess
	// past the line's end to its length must not wrap.
	var units int64
	want := int64(col)
	for i, r := range s {
		if units >= want {
			return int32(i) //nolint:gosec // G115: a line of a file under the source size limit, far below 2^31 bytes
		}
		units++
		if m.utf16 && r > 0xFFFF {
			units++
		}
	}
	return int32(min(int64(len(s))+max(want-units, 0), math.MaxInt32)) //nolint:gosec // G115: clamped to MaxInt32 above
}

// rng is r with both columns in bytes.
func (m *columnMap) rng(r scippb.Range) scippb.Range {
	if m == nil {
		return r
	}
	r.Start.Character = m.byteCol(r.Start.Line, r.Start.Character)
	r.End.Character = m.byteCol(r.End.Line, r.End.Character)
	return r
}
