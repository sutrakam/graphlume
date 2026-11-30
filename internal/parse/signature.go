package parse

import (
	"bytes"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const (
	maxSignatureBytes = 240
	maxSignatureLines = 6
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
func declarationSignature(src []byte, nameStart int) string {
	if nameStart < 0 || nameStart >= len(src) {
		return ""
	}
	start := bytes.LastIndexByte(src[:nameStart], '\n') + 1
	var b strings.Builder
	depth, lines := 0, 1
scan:
	for i := start; i < len(src) && b.Len() < maxSignatureBytes; i++ {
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
				break scan
			}
			c = ' '
		case '\r', '\t':
			c = ' '
		}
		b.WriteByte(c)
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "=>"), ":"))
	if len(s) > maxSignatureBytes {
		s = s[:maxSignatureBytes]
	}
	return strings.ToValidUTF8(s, "")
}
