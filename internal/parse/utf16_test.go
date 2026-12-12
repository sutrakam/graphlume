package parse

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func encodeUTF16(s string, bigEndian, bom bool) []byte {
	var out []byte
	order := binary.AppendByteOrder(binary.LittleEndian)
	if bigEndian {
		order = binary.BigEndian
	}
	if bom {
		out = order.AppendUint16(out, 0xFEFF)
	}
	for _, u := range utf16.Encode([]rune(s)) {
		out = order.AppendUint16(out, u)
	}
	return out
}

// A UTF-16 file decodes to UTF-8, and a position in the UTF-8 text maps back
// to the line and byte column of the original file, including after a
// surrogate pair (four bytes in the file, four in UTF-8) and a BMP letter
// (two bytes in the file, three in UTF-8 for a CJK character).
func TestUTF16PositionsRoundTrip(t *testing.T) {
	t.Parallel()
	text := "package p\n// \U0001F600 中 x\r\nfunc F() {}\n"
	for _, tc := range []struct {
		name string
		be   bool
	}{{"le", false}, {"be", true}} {
		t.Run(tc.name, func(t *testing.T) {
			raw := encodeUTF16(text, tc.be, true)
			got, m, ok := DecodeUTF16(raw)
			if !ok {
				t.Fatal("a file with a UTF-16 byte order mark was not decoded")
			}
			if string(got) != text {
				t.Fatalf("decoded %q, want %q", got, text)
			}
			// 'x' on line 2: UTF-8 col of "// 😀 中 " is 3+4+1+3+1 = 12.
			utf8Col := len("// \U0001F600 中 ")
			// In the file: "// " 6 bytes, the pair 4, " " 2, the CJK 2, " " 2 = 16.
			want := model.Position{Line: 2, Col: 16}
			if g := m.Position(model.Position{Line: 2, Col: utf8Col}); g != want {
				t.Errorf("x on line 2 maps to %+v, want %+v", g, want)
			}
			// Line 1 columns include the two-byte mark: 'p' of "package" is
			// at byte 2 of the file.
			if g := m.Position(model.Position{Line: 1, Col: 0}); g != (model.Position{Line: 1, Col: 2}) {
				t.Errorf("line 1 col 0 maps to %+v, want col 2 (after the mark)", g)
			}
			// "func" on line 3 starts at col 0 even after a CRLF line.
			if g := m.Position(model.Position{Line: 3, Col: 5}); g != (model.Position{Line: 3, Col: 10}) {
				t.Errorf("line 3 col 5 maps to %+v, want col 10", g)
			}
			// Offsets round trip against the original bytes.
			idx := len("package p\n// \U0001F600 中 ")
			off := m.ToSource(idx)
			if off != 2+2*len(utf16.Encode([]rune("package p\n// \U0001F600 中 "))) {
				t.Errorf("ToSource(%d) = %d", idx, off)
			}
		})
	}
}

func TestDecodeUTF16RefusesWhatIsNotUTF16(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string][]byte{
		"plain":  []byte("package p\n"),
		"no bom": {'a', 0, 'b', 0},
		"utf32":  {0xFF, 0xFE, 0, 0, 'a', 0, 0, 0},
		"empty":  nil,
	} {
		if _, _, ok := DecodeUTF16(raw); ok {
			t.Errorf("%s decoded as UTF-16", name)
		}
	}
}

func TestResultRemapUTF16(t *testing.T) {
	t.Parallel()
	_, m, _ := DecodeUTF16(encodeUTF16("\U0001F600 f\n", false, true))
	res := &Result{
		Symbols:    []model.Symbol{{Range: model.Range{Start: model.Position{Line: 1, Col: 5}, End: model.Position{Line: 1, Col: 6}}}},
		References: []Reference{{Range: model.Range{Start: model.Position{Line: 1, Col: 5}}}},
		Imports:    []Import{{Range: model.Range{Start: model.Position{Line: 1, Col: 5}}}},
	}
	m.Remap(res)
	// BOM 2 + pair 4 + space 2 = 8.
	if c := res.Symbols[0].Range.Start.Col; c != 8 {
		t.Errorf("symbol col %d, want 8", c)
	}
	if res.References[0].Range.Start.Col != 8 || res.Imports[0].Range.Start.Col != 8 {
		t.Errorf("references and imports not remapped: %+v %+v", res.References, res.Imports)
	}
}
