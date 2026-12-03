package compress

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

const (
	redacted = "[REDACTED_SECRET]"

	minSecret = 20
	// minEntropy, in bits per character, is above English, identifiers, hex and
	// UUIDs, and near what random base64 of 40 characters or more carries.
	minEntropy = 4.75

	blobBytes = 2 << 10
)

// token is a run of the characters a credential is written in.
var token = relazy.New(`[A-Za-z0-9_\-+/=.~]{20,}`)

// keyShape is a token that says itself what it is: a vendor's key prefix, or
// the three parts of a JWT.
var keyShape = relazy.New(`^(?:sk-|pk-|rk_|sk_|pk_|gh[pousr]_|github_pat_|glpat-|xox[abprs]-|xapp-|AKIA|ASIA|AIza|ya29\.|npm_|pypi-|hf_|dop_v1_|SG\.)|^eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)

// keyContext is the text before a token that says it is a credential.
var keyContext = relazy.New(`(?i)(?:bearer\s+|basic\s+|(?:api[_-]?key|access[_-]?key|secret|token|passwd|password|credential|authorization|auth)["']?\s*[:=]\s*["']?)$`)

// Entropy is s's Shannon entropy in bits per character.
func Entropy(s string) float64 {
	var count [256]int
	for i := range len(s) {
		count[s[i]]++
	}
	var h float64
	for _, c := range count {
		if c > 0 {
			p := float64(c) / float64(len(s))
			h -= p * math.Log2(p)
		}
	}
	return h
}

// pathLike reports a token that is a file path or a dotted name rather than a
// key: slashes or dots between parts that read as words.
func pathLike(s string) bool {
	if !strings.ContainsAny(s, "/.") {
		return false
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '.' })
	if len(parts) < 2 || strings.HasPrefix(s, "eyJ") {
		return false
	}
	for _, p := range parts {
		if len(p) >= minSecret && Entropy(p) >= 4 {
			return false
		}
	}
	return true
}

// ScrubSecrets replaces credentials in s.
//
// Two rules. A token of 20 characters or more whose entropy is at least 4.75
// bits, that is not a path, and that a key's prefix, a JWT's shape or the text
// before it marks as a credential, becomes [REDACTED_SECRET]. Then the
// redactor the index uses covers the fixed formats entropy cannot: an AWS key
// id has 20 characters, and 20 characters never carry more than 4.32 bits.
func ScrubSecrets(s string) string {
	if at := token.FindAllStringIndex(s, -1); at != nil {
		var b strings.Builder
		prev := 0
		for _, m := range at {
			tok := s[m[0]:m[1]]
			before := s[max(prev, m[0]-64):m[0]]
			// KEY=value is one run of these characters; judge the value.
			if i := strings.IndexByte(tok, '='); i > 0 && i+1 < len(tok) && keyContext.MatchString(tok[:i+1]) {
				before, tok = before+tok[:i+1], tok[i+1:]
			}
			if len(tok) < minSecret || Entropy(tok) < minEntropy || pathLike(tok) ||
				(!keyShape.MatchString(tok) && !keyContext.MatchString(before)) {
				continue
			}
			b.WriteString(s[prev : m[1]-len(tok)])
			b.WriteString(redacted)
			prev = m[1]
		}
		if prev > 0 {
			b.WriteString(s[prev:])
			s = b.String()
		}
	}
	s, _ = security.Redact(s)
	return s
}

// CollapseBlobs replaces what no one reads: a run of more than 2 KB with no
// white space (base64, minified code), and a line over 2 KB that has next to
// none.
func CollapseBlobs(s string) string {
	if len(s) <= blobBytes {
		return s
	}
	lines := strings.Split(s, "\n")
	changed := false
	for i, l := range lines {
		if len(l) <= blobBytes {
			continue
		}
		if n := strings.Count(l, " ") + strings.Count(l, "\t"); n*50 < len(l) {
			if run := longestRun(l); run <= blobBytes {
				lines[i], changed = blob(len(l)), true
				continue
			}
		}
		if c := collapseRuns(l); c != l {
			lines[i], changed = c, true
		}
	}
	if !changed {
		return s
	}
	return strings.Join(lines, "\n")
}

func blob(n int) string { return fmt.Sprintf("[COLLAPSED_BLOB: %dKB]", max(1, (n+512)/1024)) }

func longestRun(l string) int {
	n := 0
	for _, f := range strings.Fields(l) {
		n = max(n, len(f))
	}
	return n
}

func collapseRuns(l string) string {
	var b strings.Builder
	for len(l) > 0 {
		end := strings.IndexFunc(l, unicode.IsSpace)
		if end < 0 {
			end = len(l)
		}
		if end > blobBytes {
			b.WriteString(blob(end))
		} else {
			b.WriteString(l[:end])
		}
		l = l[end:]
		next := strings.IndexFunc(l, func(r rune) bool { return !unicode.IsSpace(r) })
		if next < 0 {
			next = len(l)
		}
		b.WriteString(l[:next])
		l = l[next:]
	}
	return b.String()
}
