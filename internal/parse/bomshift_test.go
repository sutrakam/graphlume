package parse

import (
	"strings"
	"testing"
)

// TestBOMDoesNotIndentLineOne: for a grammar that reads the indentation of
// line 1, a byte order mark must not count as three columns of it. The mark
// blanked in place made Nim end each proc at its signature and YAML read the
// document as an error. Positions stay those of the file as written: line 1
// three bytes to the right, every other line unchanged.
func TestBOMDoesNotIndentLineOne(t *testing.T) {
	cases := []struct{ path, src string }{
		{"a.nim", "import ./helpers\n\nproc shout(s: string): string =\n  s\n"},
		{"a.nim", "proc first(): int =\n  1\n"},
		{"compose.yaml", "name: shop\nx-env: &common\n  LOG_LEVEL: info\n"},
	}
	for _, c := range cases {
		for _, eol := range []string{"\n", "\r\n"} {
			src := strings.ReplaceAll(c.src, "\n", eol)
			plain := parseAsIndexed(t, c.path, src)
			marked := parseAsIndexed(t, c.path, "\xEF\xBB\xBF"+src)
			if len(plain.Symbols) == 0 {
				t.Fatalf("%s: nothing extracted without the mark", c.path)
			}
			if marked.ErrorNodes != plain.ErrorNodes || len(marked.Symbols) != len(plain.Symbols) {
				t.Fatalf("%s (%q): with the mark %d symbols, %d errors; without %d, %d",
					c.path, eol, len(marked.Symbols), marked.ErrorNodes, len(plain.Symbols), plain.ErrorNodes)
			}
			for i, p := range plain.Symbols {
				m := marked.Symbols[i]
				want := p.Range
				if want.Start.Line == 1 {
					want.Start.Col += 3
				}
				if want.End.Line == 1 {
					want.End.Col += 3
				}
				if m.Name != p.Name || m.Range != want {
					t.Errorf("%s (%q): %s %+v with the mark, want %s %+v", c.path, eol, m.Name, m.Range, p.Name, want)
				}
			}
		}
	}
}
