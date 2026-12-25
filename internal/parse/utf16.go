package parse

import (
	"github.com/sutrakam/graphlume/internal/langdetect"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/pkg/model"
)

// IsUTF16 is langdetect.IsUTF16, kept here for the decoder's callers.
func IsUTF16(src []byte) bool { return langdetect.IsUTF16(src) }

// OffsetMap maps byte offsets and positions in the UTF-8 text DecodeUTF16
// produced back to the original UTF-16 file, so a symbol found in the decoded
// text is reported at the line and byte column a reader of the file sees.
type OffsetMap struct {
	// src[i] is the byte offset in the original file of the character that
	// holds UTF-8 byte i; src[len(text)] is the length of the original.
	src []int32
	// lineStart[l] is the UTF-8 offset at which line l+1 starts.
	lineStart []int32
}

// DecodeUTF16 transcodes a UTF-16 file (little or big endian, found by its
// byte order mark) to UTF-8 and returns the map back to the original bytes.
// ok is false when src carries no UTF-16 mark. An unpaired surrogate becomes
// U+FFFD and a trailing odd byte is dropped. Line breaks survive unchanged,
// so a line number is the same in both texts.
func DecodeUTF16(src []byte) (text []byte, m *OffsetMap, ok bool) {
	if !IsUTF16(src) {
		return nil, nil, false
	}
	be := src[0] == 0xFE
	unit := func(i int) rune {
		if be {
			return rune(src[i])<<8 | rune(src[i+1])
		}
		return rune(src[i+1])<<8 | rune(src[i])
	}
	n := (len(src) - 2) / 2
	text = make([]byte, 0, n+n/2)
	offs := make([]int32, 0, n+n/2+1)
	starts := []int32{0}
	for i := 2; i+1 < len(src); {
		start, r := i, unit(i)
		i += 2
		switch {
		case r >= 0xD800 && r < 0xDC00 && i+1 < len(src) && unit(i) >= 0xDC00 && unit(i) < 0xE000:
			r = 0x10000 + (r-0xD800)<<10 + (unit(i) - 0xDC00)
			i += 2
		case r >= 0xD800 && r < 0xE000:
			r = utf8.RuneError
		}
		before := len(text)
		text = utf8.AppendRune(text, r)
		for k := before; k < len(text); k++ {
			offs = append(offs, int32(start))
		}
		if r == '\n' {
			starts = append(starts, int32(len(text))) //nolint:gosec // G115: offsets of a file under the indexer's size limit, far below 2 GiB
		}
	}
	offs = append(offs, int32(len(src))) //nolint:gosec // G115: as above
	return text, &OffsetMap{src: offs, lineStart: starts}, true
}

// ToSource is the byte offset in the original file of UTF-8 offset off.
func (m *OffsetMap) ToSource(off int) int {
	if off < 0 {
		off = 0
	}
	if off >= len(m.src) {
		off = len(m.src) - 1
	}
	return int(m.src[off])
}

// Position maps a 1-based line and 0-based UTF-8 byte column to the same line
// and the byte column in the original file. Line 1 counts the byte order mark,
// so a column is always a byte offset from the start of the line in the file.
func (m *OffsetMap) Position(p model.Position) model.Position {
	if p.Line < 1 || p.Line > len(m.lineStart) {
		return p
	}
	ls := int(m.lineStart[p.Line-1])
	col := m.ToSource(ls+p.Col) - m.lineSource(p.Line)
	if col < 0 {
		col = 0
	}
	return model.Position{Line: p.Line, Col: col}
}

func (m *OffsetMap) lineSource(line int) int {
	if line == 1 {
		return 0
	}
	return m.ToSource(int(m.lineStart[line-1]))
}

func (m *OffsetMap) rng(r model.Range) model.Range {
	return model.Range{Start: m.Position(r.Start), End: m.Position(r.End)}
}

// Remap rewrites every position in a parse of decoded text to the original
// file's, in place.
func (m *OffsetMap) Remap(res *Result) {
	if m == nil || res == nil {
		return
	}
	for i := range res.Symbols {
		res.Symbols[i].Range = m.rng(res.Symbols[i].Range)
	}
	for i := range res.References {
		res.References[i].Range = m.rng(res.References[i].Range)
		if res.References[i].Value.Line > 0 {
			res.References[i].Value = m.Position(res.References[i].Value)
		}
	}
	for i := range res.Imports {
		res.Imports[i].Range = m.rng(res.Imports[i].Range)
		res.Imports[i].Scopes = mapScopes(res.Imports[i].Scopes, m.rng)
	}
}
