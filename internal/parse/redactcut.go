package parse

import (
	"strings"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/security"
)

// Signatures, docs and rationale comments are kept to a length limit, and
// the write path redacts what is kept. A credential the limit cuts through
// would reach the write path as its first few bytes, which no longer look
// like a credential, so text that is about to be cut is redacted here first,
// while the whole credential is still in view.

// redactCutSignature is sig, the collapsed text of a declaration scan that a
// limit ended, with the credentials in it redacted. scanned is the scan's
// text before collapsing and rest the source that follows it; up to
// cutRedactLookahead bytes of rest are read so a credential that runs past
// the limit is seen whole.
func redactCutSignature(sig, scanned string, rest []byte) string {
	if len(rest) > cutRedactLookahead {
		rest = rest[:cutRedactLookahead]
	}
	tail := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, string(rest))
	// Collapsing keeps sig a prefix of the collapsed whole: only a run of
	// spaces at the join can differ, and sig ends with none.
	whole := strings.Join(strings.Fields(scanned+tail), " ")
	if !strings.HasPrefix(whole, sig) {
		whole = sig
	}
	return security.RedactCut(whole, len(sig))
}

// cutRunesRedacted is s cut to n characters, with a credential the cut goes
// through redacted whole. s under the limit is returned as it is.
func cutRunesRedacted(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	s = security.RedactCutRunes(s, n)
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}
