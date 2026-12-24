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
// detector that keeps them out of the index. It names the line and the kind of
// credential, never the value. A test file's are a warning: most are made up.
func CheckSecrets(path string, baseContent, headContent []byte) []Finding {
	if len(headContent) > maxSecretScanBytes || strings.ContainsRune(string(headContent[:min(len(headContent), 8000)]), 0) {
		return nil
	}
	head := string(headContent)
	_, found := security.Redact(head)
	if len(found) == 0 {
		return nil
	}
	had := map[string]int{}
	for line := range strings.Lines(string(baseContent)) {
		had[strings.TrimSpace(line)]++
	}
	lines := strings.Split(head, "\n")
	severity := SeverityBlock
	if isTestFilePath(path) {
		severity = SeverityWarn
	}
	var out []Finding
	seen := map[int]bool{}
	for _, f := range found {
		if f.Line < 1 || f.Line > len(lines) || seen[f.Line] {
			continue
		}
		seen[f.Line] = true
		if text := strings.TrimSpace(lines[f.Line-1]); had[text] > 0 {
			had[text]--
			continue
		}
		out = append(out, Finding{
			RuleID: RuleSecretAdded, Severity: severity, FilePath: filepath.ToSlash(path), Line: f.Line,
			Message: fmt.Sprintf("the change adds what looks like a credential (%s); keep it out of the repository", f.Category),
		})
	}
	return out
}
