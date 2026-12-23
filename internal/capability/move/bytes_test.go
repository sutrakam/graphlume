package move

import (
	"bytes"
	"strings"
	"testing"
)

// Audit 14: a move edits two spans — the declaration cut from the source and
// the text appended to the target — and nothing else. A file's line endings,
// its byte-order mark, its missing final newline and its encoding are the
// author's, so they are kept or the move is refused.
func TestMoveKeepsEveryByteOutsideItsSpans(t *testing.T) {
	const (
		keep   = "package p\n\n// Keep stays.\nfunc Keep() int { return 1 }\n"
		moved  = "\n// Moved goes.\nfunc Moved() int { return 2 }\n"
		target = "package p\n\n// Other is the target's.\nfunc Other() int { return 3 }"
	)
	bom := "\xEF\xBB\xBF"
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	cases := []struct {
		name           string
		source, target string
		eol            string
		finalEOL       bool // the target ends in a line ending after the move
		bom            bool // the source and target keep a BOM
	}{
		{name: "LF", source: keep + moved, target: target + "\n", eol: "\n", finalEOL: true},
		{name: "CRLF", source: crlf(keep + moved), target: crlf(target + "\n"), eol: "\r\n", finalEOL: true},
		{name: "no final newline", source: keep + strings.TrimSuffix(moved, "\n"), target: target, eol: "\n"},
		{name: "CRLF no final newline", source: crlf(keep + moved), target: crlf(target), eol: "\r\n"},
		{name: "BOM", source: bom + keep + moved, target: bom + target + "\n", eol: "\n", finalEOL: true, bom: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := planOf(t, "Moved", "a.go", "b.go", map[string]string{"a.go": tc.source, "b.go": tc.target}, nil)
			src, dst := mustApply(t, p)

			// The source loses exactly the declaration: everything before it
			// is byte-identical.
			wantKeep := keep
			if tc.eol == "\r\n" {
				wantKeep = crlf(keep)
			}
			if tc.bom {
				wantKeep = bom + wantKeep
			}
			if src != wantKeep {
				t.Errorf("source after the move:\n%q\nwant\n%q", src, wantKeep)
			}
			// The target keeps every byte it had, then gains the declaration
			// in its own line ending.
			prefix := strings.TrimRight(tc.target, "\r\n")
			if !strings.HasPrefix(dst, prefix) {
				t.Errorf("target's original bytes changed:\n%q\nwant prefix\n%q", dst, prefix)
			}
			if !strings.Contains(dst, "func Moved() int { return 2 }") {
				t.Fatalf("target lacks the declaration:\n%q", dst)
			}
			for _, out := range []string{src, dst} {
				lf := strings.Count(out, "\n")
				cr := strings.Count(out, "\r\n")
				if tc.eol == "\r\n" && cr != lf {
					t.Errorf("mixed line endings (%d LF, %d CRLF):\n%q", lf, cr, out)
				}
				if tc.eol == "\n" && cr != 0 {
					t.Errorf("CRLF introduced into an LF file:\n%q", out)
				}
			}
			if got := strings.HasSuffix(dst, "\n"); got != tc.finalEOL {
				t.Errorf("target ends in a newline: %t, want %t:\n%q", got, tc.finalEOL, dst)
			}
			if tc.bom && (!strings.HasPrefix(src, bom) || !strings.HasPrefix(dst, bom)) {
				t.Errorf("a BOM was dropped")
			}
		})
	}

	// A file that is not UTF-8 is not Go the compiler accepts; it is refused,
	// never re-encoded.
	latin1 := "package p\n\n// caf\xE9\nfunc Keep() int { return 1 }\n" + moved
	p := planOf(t, "Moved", "a.go", "b.go", map[string]string{"a.go": latin1, "b.go": target + "\n"}, nil)
	if p.OK() && !bytes.Equal(p.SourceAfter[:len(latin1)-len(moved)], []byte(latin1[:len(latin1)-len(moved)])) {
		t.Errorf("a Latin-1 source was re-encoded:\n%q", p.SourceAfter)
	}
}
