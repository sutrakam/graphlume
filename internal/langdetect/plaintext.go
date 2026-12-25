package langdetect

import (
	"bytes"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/security"
)

// PlainText is the language of a file that is read for its text alone: prose,
// a configuration format or a source language no grammar is compiled in for.
// It is not a grammar. Such a file is searchable and yields no definitions.
const PlainText = "text"

// MaxPlainTextBytes is the largest file taken as plain text because nothing
// else claims it.
//
// The files people write by hand and search for (a licence, a Procfile, notes,
// a build file of an unknown tool) are far below it; what is above it is
// nearly always an export or a generated list, and would cost more index than
// all the others together.
const MaxPlainTextBytes = 64 << 10

// The shape of a file whose bytes are text but whose content is data. See
// readsAsProse.
const (
	maxTokenBytes     = 512
	maxMeanTokenBytes = 32
	bareTokenBytes    = 16
)

// bulkTextExts are extensions of text that a tool writes and nobody searches:
// lock files and checksums, source maps, test snapshots, logs. A gettext
// catalogue is here because the index reads it by its format instead.
var bulkTextExts = map[string]bool{
	".lock": true, ".sum": true, ".map": true, ".snap": true, ".log": true,
	".po": true, ".pot": true,
}

// secretWords mark a file name that says the content is a credential in some
// format the redactor has no pattern for, such as a password alone on a line.
// Added to security.IsSecretBearingPath, which knows the names tools use.
var secretWords = []string{
	"secret", "passw", "credential", "token", "vault", "apikey", "api_key", "api-key",
	"private_key", "private-key", "privatekey", "_history",
}

// DetectSized is Detect for a file of size bytes, with one more step: a small
// file nothing recognised, whose head reads as text a person wrote, is
// PlainText rather than nothing, so its words can be found. A file an override
// marks NoLanguage stays without one.
func (d *Detector) DetectSized(rel string, head []byte, size int64, neighbours func() Neighbours) Result {
	r := d.Detect(rel, head, neighbours)
	if r.Language == "" && r.Method != ByOverride && isSmallText(rel, head, size) {
		return Result{Language: PlainText, Method: ByContent, Recognised: r.Recognised}
	}
	return r
}

// isSmallText reports whether a file nothing recognised is worth indexing for
// its text: small, not a tool's output, not named like a credential, and prose
// or code rather than data.
func isSmallText(rel string, head []byte, size int64) bool {
	if size <= 0 || size > MaxPlainTextBytes || len(head) == 0 {
		return false
	}
	base := strings.ToLower(path.Base(rel))
	if bulkTextExts[path.Ext(base)] || strings.Contains(base, ".min.") {
		return false
	}
	if security.IsSecretBearingPath(rel) {
		return false
	}
	for _, w := range secretWords {
		if strings.Contains(base, w) {
			return false
		}
	}
	return readsAsProse(bytes.TrimPrefix(head, utf8BOM))
}

// readsAsProse reports whether head is UTF-8 text whose words are worth
// searching. Refused: control characters, more digits than letters (a table
// of numbers, the path data of a drawing), one unbroken run too long to be a
// word (minified code), long words on average (base64, a list of checksums),
// and a file that is a single long word, which is what a key looks like.
func readsAsProse(head []byte) bool {
	var letters, digits, words, wordBytes, run, longest int
	endWord := func() {
		if run > 0 {
			words++
			wordBytes += run
			longest = max(longest, run)
			run = 0
		}
	}
	for i := 0; i < len(head); {
		c := head[i]
		if c >= utf8.RuneSelf {
			r, n := utf8.DecodeRune(head[i:])
			if r == utf8.RuneError && n <= 1 {
				if len(head)-i < utf8.UTFMax && !utf8.FullRune(head[i:]) {
					break // the head ends inside a character
				}
				return false
			}
			// A script written without spaces has no long words, so the
			// length of a word is counted in ASCII only.
			endWord()
			letters++
			i += n
			continue
		}
		i++
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			endWord()
			continue
		case c < ' ' || c == 0x7f:
			return false
		case c >= '0' && c <= '9':
			digits++
		case isWordByte(c) && c != '_':
			letters++
		}
		run++
	}
	endWord()
	if letters == 0 || digits > letters || longest > maxTokenBytes {
		return false
	}
	if words == 1 && wordBytes >= bareTokenBytes {
		return false
	}
	return words == 0 || wordBytes/words <= maxMeanTokenBytes
}
