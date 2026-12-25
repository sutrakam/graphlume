package diffguard

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/security"
)

// ChangedFunctions names every function and method in either version of a
// file, true for one whose text differs between them or that only one of them
// has: a function taken away is a change to its callers. The methods of two
// types that share a name are one entry. A name that is absent is a form the
// engine does not read, so nothing is known of it. ok is false for a language
// the engine does not read.
func (e *Engine) ChangedFunctions(ctx context.Context, path string, baseContent, headContent []byte) (names map[string]bool, ok bool, err error) {
	lang := DetectLanguage(path)
	if lang == "" {
		return nil, false, nil
	}
	before, after, err := e.bothFacts(ctx, lang, path, baseContent, headContent)
	if err != nil {
		return nil, false, err
	}
	names = map[string]bool{}
	for name, texts := range after.texts {
		names[name] = !slices.Equal(texts, before.texts[name])
	}
	for name := range before.texts {
		if _, ok := after.texts[name]; !ok {
			names[name] = true
		}
	}
	return names, true, nil
}

// factsKey is one version of one file.
type factsKey struct {
	lang, path string
	sum        [sha256.Size]byte
}

// maxCachedFacts bounds the versions an engine remembers. The checks of one
// file follow each other, so few are ever asked for again.
const maxCachedFacts = 16

// facts is analyze, remembering the last versions read: every check of a file
// reads the same two.
func (e *Engine) facts(ctx context.Context, lang, path string, src []byte) (*fileFacts, error) {
	k := factsKey{lang: lang, path: path, sum: sha256.Sum256(src)}
	e.mu.Lock()
	f := e.read[k]
	e.mu.Unlock()
	if f != nil {
		return f, nil
	}
	f, err := e.analyze(ctx, lang, path, src)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.read == nil || len(e.read) >= maxCachedFacts {
		e.read = make(map[factsKey]*fileFacts, maxCachedFacts)
	}
	e.read[k] = f
	return f, nil
}

// bothFacts reads a file's two versions, at the same time: parsing is nearly
// all a check costs.
func (e *Engine) bothFacts(ctx context.Context, lang, path string, baseContent, headContent []byte) (before, after *fileFacts, err error) {
	var baseErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		before, baseErr = e.facts(ctx, lang, path, baseContent)
	}()
	after, err = e.facts(ctx, lang, path, headContent)
	<-done
	if err = errors.Join(baseErr, err); err != nil {
		return nil, nil, err
	}
	return before, after, nil
}

// maxSecretScanBytes is the largest file whose added lines are looked at.
const maxSecretScanBytes = 2 << 20

// CheckSecrets flags credentials on lines the change adds (AST006), with the
// detector that keeps them out of the index. That detector masks too much
// rather than too little, so only a value in an issuer's own format blocks; one
// that is known by the name beside it (a password, a token) is a warning, as
// everything in a test file is. A finding names the line and the kind of
// credential, never the value.
func CheckSecrets(path string, baseContent, headContent []byte, isTest bool) []Finding {
	if len(headContent) > maxSecretScanBytes || strings.ContainsRune(string(headContent[:min(len(headContent), 8000)]), 0) {
		return nil
	}
	head := string(headContent)
	found := security.DetectIn(path, head)
	if len(found) == 0 {
		return nil
	}
	// By the value and not by its line: a private key is many lines, and the
	// first of them is the same in every key.
	had := map[string]int{}
	before := security.DetectIn(path, string(baseContent))
	for _, v := range secretValues(string(baseContent), before) {
		had[v]++
	}
	var out []Finding
	at := map[int]int{} // line to its finding
	for i, v := range secretValues(head, found) {
		f := found[i]
		if had[v] > 0 {
			had[v]--
			continue
		}
		cat, issued := issuedCategory(f.Category, v)
		if issued && documentedExample(cat, v) {
			continue
		}
		f.Category = cat
		severity := SeverityWarn
		if issued && !isTest {
			severity = SeverityBlock
		}
		if n, seen := at[f.Line]; seen {
			if severity == SeverityBlock && out[n].Severity != SeverityBlock {
				out[n].Severity, out[n].Message = severity, secretMessage(f)
			}
			continue
		}
		at[f.Line] = len(out)
		out = append(out, Finding{
			RuleID: RuleSecretAdded, Severity: severity, FilePath: filepath.ToSlash(path), Line: f.Line, Message: secretMessage(f),
		})
	}
	return out
}

// secretValues is the text of each finding of Redact(text), in order.
func secretValues(text string, found []security.Finding) []string {
	starts := []int{0}
	for i := range len(text) {
		if text[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	out := make([]string, len(found))
	for i, f := range found {
		if f.Line < 1 || f.Line > len(starts) {
			continue
		}
		from := min(starts[f.Line-1]+max(f.Col, 0), len(text))
		out[i] = text[from:min(from+f.Length, len(text))]
	}
	return out
}

// issuedCategory is the category of a found value, and whether an issuer's own
// format is in it. The detector names a value by what surrounds it when it can
// (a password in a URL, a bearer token), so the value is looked at again alone
// and in its parts.
func issuedCategory(c security.Category, value string) (security.Category, bool) {
	if issuerFormat(c) {
		return c, true
	}
	for _, part := range append(strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(" \t\r\n:@/?&=,;'\"", r) }), value) {
		for _, f := range security.Detect(part) {
			if issuerFormat(f.Category) {
				return f.Category, true
			}
		}
	}
	return c, false
}

func secretMessage(f security.Finding) string {
	return fmt.Sprintf("the change adds what looks like a credential (%s); keep it out of the repository", f.Category)
}

// issuerFormat reports a credential recognised by its own form, not by the
// name it is assigned to.
func issuerFormat(c security.Category) bool {
	switch c {
	case security.CategoryPassword, security.CategoryAPIKey, security.CategoryToken, security.CategorySecret,
		security.CategoryHighEntropy, security.CategoryConnectionString, security.CategoryJWT, security.CategorySensitiveFile:
		return false
	}
	return true
}

// documentedExample reports a key AWS publishes to be used in examples; both
// halves of the pair hold the word.
func documentedExample(c security.Category, value string) bool {
	return (c == security.CategoryAWSAccessKey || c == security.CategoryAWSSecretKey) && strings.Contains(value, "EXAMPLE")
}

// CheckSecretFile is the check of a file whose name says it holds credentials
// (.env, a private key). One the change adds is reported for its name, and
// blocks when a credential is found in it; in one that was there, what counts
// is a credential the change adds. An example of such a file is meant to be
// committed, so only a value in an issuer's format counts in it.
func CheckSecretFile(path string, baseContent, headContent []byte, added, isTest bool) []Finding {
	found := CheckSecrets(path, baseContent, headContent, isTest)
	if exampleFile(path) {
		return slices.DeleteFunc(found, func(f Finding) bool { return f.Severity != SeverityBlock })
	}
	if len(found) == 0 && !added {
		return nil
	}
	f := Finding{RuleID: RuleSecretAdded, Severity: SeverityWarn, FilePath: filepath.ToSlash(path), Line: 1,
		Message: "the change adds a file of a kind that holds credentials; keep it out of the repository"}
	if len(found) > 0 {
		f.Line, f.Message = found[0].Line, "the change puts a credential in a file kept for them; keep it out of the repository"
		if !isTest {
			f.Severity = SeverityBlock
		}
	}
	return []Finding{f}
}

func exampleFile(path string) bool {
	base := strings.ToLower(filepath.Base(filepath.ToSlash(path)))
	for _, w := range []string{"example", "sample", "template", "dist"} {
		if strings.HasSuffix(base, "."+w) || strings.Contains(base, "."+w+".") {
			return true
		}
	}
	return false
}
