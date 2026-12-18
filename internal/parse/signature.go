package parse

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

const (
	maxSignatureBytes = 240
	maxSignatureLines = 6
	// cutRedactLookahead is how far past a length or line limit the text is
	// read to redact a credential the limit cuts through (redactcut.go).
	cutRedactLookahead = 4096
)

// hasSignature reports the kinds whose declaration text is worth keeping:
// what an agent would otherwise open the file to read.
func hasSignature(k model.EntityKind) bool {
	switch k {
	case model.KindFunction, model.KindMethod, model.KindClass, model.KindInterface, model.KindTypeAlias:
		return true
	}
	return false
}

// declarationSignature reads the declaration whose name starts at byte
// nameStart of src: from the first non-blank byte of the name's line to the
// body opener ('{' or ';' outside brackets, or the end of a line once the
// brackets are balanced), on one line, without a trailing ':' or "=>".
// Annotations and decorators on earlier lines are not included.
//
// A declaration the length or line limit ends early is redacted here, with
// the text after the limit in view, so a credential the limit cuts through
// is replaced whole instead of leaving its first bytes. A declaration that
// fits is returned as written; the write path redacts it.
func declarationSignature(src []byte, nameStart int) string {
	if nameStart < 0 || nameStart >= len(src) {
		return ""
	}
	start := bytes.LastIndexByte(src[:nameStart], '\n') + 1
	var b strings.Builder
	depth, lines := 0, 1
	limited := false // a limit ended the scan, not the declaration's end
	i := start
scan:
	for ; i < len(src); i++ {
		if b.Len() >= maxSignatureBytes {
			limited = true
			break
		}
		c := src[i]
		switch c {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case '{', ';':
			if depth == 0 && i > nameStart {
				break scan
			}
		case '\n':
			if depth == 0 && i > nameStart {
				break scan
			}
			if lines++; lines > maxSignatureLines {
				limited = true
				break scan
			}
			c = ' '
		case '\r', '\t':
			c = ' '
		}
		b.WriteByte(c)
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	if limited {
		s = redactCutSignature(s, b.String(), src[i:])
	}
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "=>"), ":"))
	if len(s) > maxSignatureBytes {
		s = s[:maxSignatureBytes]
	}
	return strings.ToValidUTF8(s, "")
}

// definitionHashes sets sym.SigHash and sym.BodyHash (gap K7) for a
// definition whose name starts at byte nameStart of src and whose node spans
// [declStart, end).
//
// The declaration runs from the first of the node's start and the name's
// line start, extended over the decorator or attribute lines directly above
// it (`@x`, `#[x]`, `[X]`), to the body opener found as declarationSignature
// finds it; the body is the rest of the node. SigHash hashes the kind, the
// name, the declaration with its whitespace collapsed and the flags the
// resolver judges a candidate by; BodyHash hashes the body's bytes. A
// declaration whose opener is not found before end is all declaration, so
// any edit to it is a signature change.
func definitionHashes(src []byte, sym *model.Symbol, declStart, nameStart, end int) {
	if nameStart < 0 || nameStart >= len(src) || end > len(src) || end <= nameStart {
		return
	}
	lineStart := bytes.LastIndexByte(src[:nameStart], '\n') + 1
	start := min(max(declStart, 0), lineStart)
	for start > 0 {
		prev := bytes.LastIndexByte(src[:start-1], '\n') + 1
		line := bytes.TrimSpace(src[prev : start-1])
		if len(line) == 0 || (line[0] != '@' && !bytes.HasPrefix(line, []byte("#[")) && line[0] != '[') {
			break
		}
		start = prev
	}
	opener := declarationOpener(src, lineStart, nameStart, end)
	decl := strings.Join(strings.Fields(string(src[start:opener])), " ")

	sig := sha256.New()
	for _, part := range []string{string(sym.Kind), sym.Name, decl, sym.ReturnType, strconv.Itoa(int(sym.ParamCount)),
		strconv.FormatBool(sym.Exported), strconv.Itoa(sym.Flags())} {
		sig.Write([]byte(strconv.Itoa(len(part))))
		sig.Write([]byte{':'})
		sig.Write([]byte(part))
	}
	body := sha256.Sum256(src[opener:end])
	sym.SigHash, sym.BodyHash = hash64(sig.Sum(nil)), hash64(body[:])
}

// declarationOpener is the offset of the body opener of the declaration
// whose name starts at nameStart: '{' or ';' outside brackets, or a line end
// once the brackets are balanced, after the name. end when there is none
// before end.
func declarationOpener(src []byte, lineStart, nameStart, end int) int {
	depth := 0
	for i := lineStart; i < end; i++ {
		switch src[i] {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case '{', ';', '\n':
			if depth == 0 && i > nameStart {
				return i
			}
		}
	}
	return end
}

// hash64 is the first eight bytes of a digest as a non-zero int64: 0 is
// reserved for "not computed".
func hash64(sum []byte) int64 {
	if v := int64(binary.BigEndian.Uint64(sum[:8])); v != 0 { //nolint:gosec // G115: reinterpreting eight digest bytes; any value is a valid hash
		return v
	}
	return 1
}

// offsetOf is the byte offset of pos (1-based line, byte column) in src,
// clamped to src.
func offsetOf(src []byte, pos model.Position) int {
	off := 0
	for line := 1; line < pos.Line; line++ {
		i := bytes.IndexByte(src[off:], '\n')
		if i < 0 {
			return len(src)
		}
		off += i + 1
	}
	return min(off+max(pos.Col, 0), len(src))
}
