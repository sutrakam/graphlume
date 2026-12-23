// Package untrusted makes repository text safe to show as SOURCE EVIDENCE.
//
// Evidence is the one part of an answer GraphLume did not write: an excerpt,
// a signature, a name read from a file. Whoever controls the repository
// controls that text, so it is shown as the file has it except for what could
// let it pass for something else:
//
//   - a control character (but a tab), which could break a line or drive a
//     terminal, becomes U+FFFD;
//   - a line that would read as a section banner ("=== ...") or as a role
//     heading ("### system", "### user", ...) is quoted with BannerQuote;
//   - a chat-template or role token ("<|im_start|>", "<<SYS>>", "[INST]"),
//     which a model or a template parser could read as a turn boundary, has
//     its brackets swapped for look-alikes that no template uses, so the word
//     stays readable but the token is gone.
//
// Text keeps the lines of what it is given and grows it by a bounded amount:
// at most len(BannerQuote) per line and eight bytes per token.
package untrusted

import (
	"regexp"
	"strings"
)

// ControlReplacement stands where a control character was.
const ControlReplacement = "�"

// BannerQuote is put in front of a line that would otherwise read as a
// section banner or a role heading.
const BannerQuote = "| "

// IsControl reports whether r would let text break a line or drive a
// terminal: a C0 control, DEL, a C1 control, or a Unicode line or paragraph
// separator.
func IsControl(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == ' ' || r == ' '
}

func isEvidenceControl(r rune) bool { return r != '\t' && IsControl(r) }

// chatToken matches the tokens chat templates use to open and close turns or
// a system prompt: "<|name|>" (with ASCII or fullwidth bars), "<<SYS>>",
// "<</SYS>>", "[INST]" and "[/INST]". "<|>", an operator in several
// languages, has no name and is not matched.
var chatToken = regexp.MustCompile(`(?i)<[|｜][^\s|｜<>]{1,64}[|｜]>|<</?sys>>|\[/?inst\]`)

// roleHeading matches a line, leading blanks dropped, that starts the way a
// role section of an instruction prompt does.
var roleHeading = regexp.MustCompile(`(?i)^#{2,}\s*(system|user|assistant|instructions?)\b`)

// Text is s as it may appear under SOURCE EVIDENCE: its lines as the file has
// them, except that a CRLF ending is a newline and the changes the package
// comment lists are made.
func Text(s string) string {
	if !NeedsScrub(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for len(s) > 0 {
		line := s
		rest := ""
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			line, rest = s[:i], s[i:]
		}
		line = strings.TrimSuffix(line, "\r")
		if LooksLikeBanner(line) || looksLikeRoleHeading(line) {
			b.WriteString(BannerQuote)
		}
		if mayHoldToken(line) {
			line = chatToken.ReplaceAllStringFunc(line, defuse)
		}
		for _, r := range line {
			if isEvidenceControl(r) {
				b.WriteString(ControlReplacement)
				continue
			}
			b.WriteRune(r)
		}
		if rest != "" {
			b.WriteByte('\n')
			rest = rest[1:]
		}
		s = rest
	}
	return b.String()
}

// NeedsScrub reports whether Text would change s.
func NeedsScrub(s string) bool {
	for len(s) > 0 {
		line := s
		rest := ""
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			line, rest = s[:i], s[i+1:]
		}
		if LooksLikeBanner(line) || looksLikeRoleHeading(line) ||
			strings.ContainsFunc(line, isEvidenceControl) ||
			(mayHoldToken(line) && chatToken.MatchString(line)) {
			return true
		}
		s = rest
	}
	return false
}

// LooksLikeBanner reports whether a line, once leading blanks are dropped,
// starts the way a section banner does.
func LooksLikeBanner(line string) bool {
	return strings.HasPrefix(trimBlanks(line), "===")
}

func looksLikeRoleHeading(line string) bool {
	t := trimBlanks(line)
	return strings.HasPrefix(t, "##") && roleHeading.MatchString(t)
}

func trimBlanks(line string) string { return strings.TrimLeft(line, " \t\r\v\f") }

// mayHoldToken is a cheap test that lets almost every line skip the regular
// expression: every token starts with '<' or '['.
func mayHoldToken(line string) bool { return strings.ContainsAny(line, "<[") }

// defuse swaps every bracket of a token for a look-alike no template uses:
// "<" and ">" for "‹" and "›", "[" and "]" for "⁅" and "⁆".
var defuser = strings.NewReplacer("<", "‹", ">", "›", "[", "⁅", "]", "⁆")

func defuse(tok string) string { return defuser.Replace(tok) }
