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
// Added to security.IsSecretBearingPath, which knows the names tools use. A
// name is compared without its separators, so api_key and api-key are apikey.
var secretWords = []string{
	"secret", "passw", "passphrase", "pwd", "credential", "creds", "token", "vault",
	"apikey", "accesskey", "privatekey", "signingkey", "encryptionkey", "history",
}

// secretFolders are folder names under which a file is taken to hold a
// credential whatever it is called. The whole name must match: token/ and
// vaultclient/ are source folders.
var secretFolders = map[string]bool{
	"secret": true, "vault": true, "vaults": true, "private": true, "tokens": true, "keys": true,
	"credential": true, "passwd": true, "passphrases": true, "apikeys": true, "privatekeys": true,
}

// secretFolderWords do the same as one word of a folder name: prod-secrets,
// secrets.d, db_credentials.
var secretFolderWords = map[string]bool{
	"secrets": true, "credentials": true, "creds": true, "passwords": true,
}

// oneWordFiles are files whose single word is worth finding: a version, a
// host name. Any other file of one word is what a stored secret looks like.
var oneWordFiles = map[string]bool{
	"version": true, "version.txt": true, "runtime.txt": true, "cname": true,
	".nvmrc": true, ".node-version": true, ".python-version": true, ".ruby-version": true,
	".java-version": true, ".go-version": true, ".terraform-version": true, ".bazelversion": true,
}

// maxOneWordBytes is the longest word a file of oneWordFiles may hold: longer
// than a version, shorter than most tokens.
const maxOneWordBytes = 32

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
	if security.IsSecretBearingPath(rel) || namesSecret(rel) {
		return false
	}
	head = bytes.TrimPrefix(head, utf8BOM)
	if word := bytes.TrimSpace(head); isOneWord(word) {
		return len(word) <= maxOneWordBytes && oneWordFiles[base] ||
			strings.HasSuffix(path.Dir(rel), "META-INF/services") // a class name
	}
	return readsAsProse(head)
}

// nameSeparators are the bytes between the words of a file or folder name.
var nameSeparators = strings.NewReplacer("-", "", "_", "", ".", "", " ", "")

// namesSecret reports whether a file's name, or a folder it is in, says that it
// holds a credential.
func namesSecret(rel string) bool {
	parts := strings.Split(strings.ToLower(rel), "/")
	base := nameSeparators.Replace(parts[len(parts)-1])
	for _, w := range secretWords {
		if strings.Contains(base, w) {
			return true
		}
	}
	for _, dir := range parts[:len(parts)-1] {
		if secretFolders[nameSeparators.Replace(dir)] {
			return true
		}
		for _, w := range strings.FieldsFunc(dir, func(r rune) bool { return strings.ContainsRune("-_. ", r) }) {
			if secretFolderWords[w] {
				return true
			}
		}
	}
	return false
}

// isOneWord reports whether text is a single run of printable ASCII.
func isOneWord(text []byte) bool {
	for _, c := range text {
		if c <= ' ' || c >= 0x7f {
			return false
		}
	}
	return len(text) > 0
}

// readsAsProse reports whether head is UTF-8 text whose words are worth
// searching. Refused: control characters, more digits than letters (a table
// of numbers, the path data of a drawing), one unbroken run too long to be a
// word (minified code), and long words on average (base64, a list of
// checksums).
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
	return words == 0 || wordBytes/words <= maxMeanTokenBytes
}
