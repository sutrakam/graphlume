package parse

import (
	"bytes"
	"context"
)

// # A C or C++ file too large to parse whole, parsed in pieces
//
// A file over index.max_file_bytes is not handed to the parser whole, because
// a parse costs memory in proportion to its source. For most languages its
// definitions then come from a line scan (linescan.go) and none of its calls
// are read. In C and C++ such a file is usually a vendored single-header
// library (an audio engine, an image decoder, a generated API), written as a
// long run of top-level functions that call each other; every one of those
// calls was missing.
//
// A top-level C function ends at a `}` in the first column, and what follows
// it starts at file scope again. ParsePieces cuts the file there into pieces
// of about a quarter of the limit and parses each on its own, so no single
// parse holds more than a piece. Two things a piece would otherwise lose are
// carried across a cut:
//
//   - Lines. A piece is preceded by as many line breaks as there are lines
//     before it, so every position the parser reports is the file's own; a
//     line break costs the parser nothing.
//   - Open conditional-compilation groups. A piece that starts inside
//     `#if A ... #else` gets those directive lines written on the blank lines
//     before it, and one `#endif` per group still open where it ends, so its
//     directives balance and the parser keeps or blanks its branches as it
//     would in the whole file.
//
// What a cut cannot carry is an enclosing `namespace` or `extern "C"` block
// that is not indented: its functions are read at file scope, under no
// namespace. A definition or call is kept only from the piece whose own lines
// hold it. When the file has no cut that keeps every piece within the limit,
// ParsePieces declines and the caller falls back to the line scan.

// piecesLanguages are the languages whose oversized files are parsed in pieces.
var piecesLanguages = map[string]bool{"c": true, "cpp": true}

// PiecesLanguage reports whether an oversized file of the language is parsed
// in pieces rather than line-scanned.
func PiecesLanguage(language string) bool { return piecesLanguages[language] }

// piece is a run of whole lines of the source: lines [first, end), 0-based.
type piece struct {
	first, end int
	// open is the directive lines (each a whole source line, a continued
	// directive several) of the conditional groups open at the piece's
	// start, outermost first.
	open [][]byte
	// closeN is how many groups are open at the piece's end.
	closeN int
}

// cutPieces splits lines into pieces of at least target bytes where the file
// allows, each ending after a line that starts with `}`. It reports false
// when there is no cut at all or a piece, with what is written around it,
// would exceed limit.
func cutPieces(lines [][]byte, target, limit int) ([]piece, bool) {
	var (
		out       []piece
		stack     []pieceGroup
		inComment bool
		start     int
		size      int
		startOpen [][]byte
	)
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		commentAtStart := inComment
		inComment = scanComment(line, inComment)
		size += len(line)
		if !commentAtStart && isDirective(line) {
			j := i
			for j+1 < len(lines) && continued(lines[j]) {
				j++
				size += len(lines[j])
			}
			stack = applyDirective(stack, lines[i:j+1])
			i = j
			continue
		}
		if commentAtStart || len(line) == 0 || line[0] != '}' || size < target || i+1 == len(lines) {
			continue
		}
		out = append(out, piece{first: start, end: i + 1, open: startOpen, closeN: len(stack)})
		start, size = i+1, 0
		startOpen = flatten(stack)
	}
	if len(out) == 0 {
		return nil, false
	}
	out = append(out, piece{first: start, end: len(lines), open: startOpen, closeN: len(stack)})
	for _, p := range out {
		if len(p.open) > p.first || pieceBytes(lines, p) > limit {
			return nil, false
		}
	}
	return out, true
}

// pieceGroup is one open `#if`: its opening directive and the latest
// `#elif`/`#else` of it, each as whole source lines.
type pieceGroup struct{ open, branch [][]byte }

func applyDirective(stack []pieceGroup, text [][]byte) []pieceGroup {
	switch directiveWord(text[0]) {
	case "if", "ifdef", "ifndef":
		return append(stack, pieceGroup{open: text})
	case "elif", "else", "elifdef", "elifndef":
		if len(stack) > 0 {
			stack[len(stack)-1].branch = text
		}
	case "endif":
		if len(stack) > 0 {
			return stack[:len(stack)-1]
		}
	}
	return stack
}

// flatten is the directive lines that reopen stack, outermost first.
func flatten(stack []pieceGroup) [][]byte {
	var out [][]byte
	for _, g := range stack {
		out = append(out, g.open...)
		out = append(out, g.branch...)
	}
	return out
}

func pieceBytes(lines [][]byte, p piece) int {
	n := p.first + p.closeN*len("#endif\n")
	for _, l := range lines[p.first:p.end] {
		n += len(l)
	}
	return n
}

// pieceText is the source handed to the parser for p: line breaks up to its
// first line, the directives that reopen its groups on the last of them, its
// own lines, and an `#endif` per group still open.
func pieceText(lines [][]byte, p piece) []byte {
	var b bytes.Buffer
	b.Grow(pieceBytes(lines, p))
	for range p.first - len(p.open) {
		b.WriteByte('\n')
	}
	for _, l := range p.open {
		b.Write(l)
	}
	for _, l := range lines[p.first:p.end] {
		b.Write(l)
	}
	if p.closeN > 0 && b.Len() > 0 && b.Bytes()[b.Len()-1] != '\n' {
		b.WriteByte('\n')
	}
	for range p.closeN {
		b.WriteString("#endif\n")
	}
	return b.Bytes()
}

// splitLines splits src after each line break; every element but perhaps the
// last ends in '\n'.
func splitLines(src []byte) [][]byte {
	var out [][]byte
	for len(src) > 0 {
		i := bytes.IndexByte(src, '\n')
		if i < 0 {
			out = append(out, src)
			break
		}
		out = append(out, src[:i+1])
		src = src[i+1:]
	}
	return out
}

func isDirective(line []byte) bool {
	t := bytes.TrimLeft(line, " \t")
	return len(t) > 0 && t[0] == '#'
}

func continued(line []byte) bool {
	return bytes.HasSuffix(bytes.TrimRight(line, " \t\r\n"), []byte{'\\'})
}

// directiveWord is the keyword of a directive line: "if" for `  #  if X`.
func directiveWord(line []byte) string {
	t := bytes.TrimLeft(bytes.TrimLeft(line, " \t")[1:], " \t")
	n := 0
	for n < len(t) && (t[n] >= 'a' && t[n] <= 'z') {
		n++
	}
	return string(t[:n])
}

// scanComment reports whether a block comment is open at the end of line,
// given whether one was open at its start. String and character literals and
// line comments are skipped, so a `/*` inside them opens nothing.
func scanComment(line []byte, in bool) bool {
	for i := 0; i < len(line); i++ {
		c := line[i]
		if in {
			if c == '*' && i+1 < len(line) && line[i+1] == '/' {
				in = false
				i++
			}
			continue
		}
		switch c {
		case '/':
			if i+1 < len(line) {
				switch line[i+1] {
				case '/':
					return false
				case '*':
					in = true
					i++
				}
			}
		case '"', '\'':
			for i++; i < len(line) && line[i] != c; i++ {
				if line[i] == '\\' {
					i++
				}
			}
		}
	}
	return in
}

// ParsePieces parses src, a C or C++ file over the size limit, in pieces of
// about a quarter of limit cut at top-level boundaries, and merges what the
// pieces define, call and import. pieces is how many there were. It reports
// false, having parsed nothing, when the language is not one parsed in
// pieces or the file has no cut that keeps each piece within limit.
func ParsePieces(ctx context.Context, p Parser, path string, src []byte, limit int) (res *Result, pieces int, ok bool) {
	if p == nil || !PiecesLanguage(p.Language()) || limit <= 0 {
		return nil, 0, false
	}
	lines := splitLines(src)
	cuts, ok := cutPieces(lines, limit/4, limit)
	if !ok {
		return nil, 0, false
	}
	out := &Result{Language: p.Language(), Status: StatusOK}
	for _, pc := range cuts {
		r, err := p.Parse(ctx, path, pieceText(lines, pc))
		if err != nil {
			return nil, 0, false
		}
		if r == nil || r.Status == StatusFailed || r.Status == StatusSkipped {
			continue
		}
		mergePiece(out, r, pc.first+1, pc.end)
	}
	return out, len(cuts), true
}

// mergePiece adds to out what r found on lines [first, last] (1-based), the
// piece's own lines.
func mergePiece(out, r *Result, first, last int) {
	own := func(line int) bool { return line >= first && line <= last }
	for _, s := range r.Symbols {
		if own(s.Range.Start.Line) {
			out.Symbols = append(out.Symbols, s)
		}
	}
	for _, ref := range r.References {
		if own(ref.Range.Start.Line) {
			out.References = append(out.References, ref)
		}
	}
	for _, im := range r.Imports {
		if own(im.Range.Start.Line) {
			out.Imports = append(out.Imports, im)
		}
	}
	out.Qualifiers += r.Qualifiers
	out.MacrosMasked += r.MacrosMasked
	out.BranchesBlanked += r.BranchesBlanked
	out.RecoveredByShape += r.RecoveredByShape
	out.RecoveredByBackend += r.RecoveredByBackend
}
