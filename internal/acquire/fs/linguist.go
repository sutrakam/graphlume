package fs

import (
	"os"
	"strings"
)

// attrState is what one .gitattributes line says about one linguist attribute.
// The zero value means the line does not mention the attribute at all, which
// must not overwrite an earlier line's answer.
type attrState uint8

const (
	attrNone  attrState = iota // the line is silent about the attribute
	attrUnset                  // "!attr": the attribute is unspecified
	attrSet                    // "attr" or "attr=true"
	attrClear                  // "-attr" or "attr=false"
)

// linguistRule is one .gitattributes line that names linguist-generated or
// linguist-vendored. It keeps the line's pattern and its answer for each of the
// two attributes.
type linguistRule struct {
	pat       pattern
	generated attrState
	vendored  attrState
}

// LinguistClass reports whether the repository's root .gitattributes marks the
// repo-relative path rel as generated (linguist-generated) or vendored
// (linguist-vendored). Those are the attributes GitHub's linguist honours, so a
// repository that already tells GitHub which files are machine-written or
// third-party gets the same answer here.
//
// Patterns follow gitignore syntax, and for each attribute the last matching
// line wins. "attr" and "attr=true" set it, "-attr" and "attr=false" clear it,
// and "!attr" makes it unspecified again. Only the root .gitattributes is read;
// nested files are not.
func (w *Walker) LinguistClass(rel string) (generated, vendored bool) {
	w.linguistOnce.Do(func() { w.linguist = loadLinguistRules(w.root) })
	return classifyLinguist(w.linguist, rel)
}

// loadLinguistRules parses the root .gitattributes of root. A missing or
// unreadable file yields no rules: it must not abort indexing.
func loadLinguistRules(root string) []linguistRule {
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer func() { _ = rootHandle.Close() }()

	data, err := readCapped(rootHandle, ".gitattributes", maxIgnoreFileBytes)
	if err != nil {
		return nil
	}
	var rules []linguistRule
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		// A leading "#" is a comment, "[" names a macro and "!" is not valid in
		// the pattern position: none of them is a path rule.
		if strings.HasPrefix(fields[0], "#") || strings.HasPrefix(fields[0], "[") || strings.HasPrefix(fields[0], "!") {
			continue
		}
		pat, ok := compilePattern(fields[0], "")
		if !ok {
			continue
		}
		r := linguistRule{pat: pat}
		for _, attr := range fields[1:] {
			name, value, hasValue := strings.Cut(attr, "=")
			switch {
			case name == "linguist-generated":
				r.generated = attrStateFor(attrSet, name, value, hasValue)
			case name == "-linguist-generated":
				r.generated = attrClear
			case name == "!linguist-generated":
				r.generated = attrUnset
			case name == "linguist-vendored":
				r.vendored = attrStateFor(attrSet, name, value, hasValue)
			case name == "-linguist-vendored":
				r.vendored = attrClear
			case name == "!linguist-vendored":
				r.vendored = attrUnset
			}
		}
		if r.generated != attrNone || r.vendored != attrNone {
			rules = append(rules, r)
		}
	}
	return rules
}

// attrStateFor turns "attr" or "attr=value" into a state: a bare attribute or
// the value "true" sets it, and any other value clears it.
func attrStateFor(set attrState, name, value string, hasValue bool) attrState {
	if !hasValue || value == "true" {
		return set
	}
	return attrClear
}

// classifyLinguist applies every matching rule in file order. Each attribute
// keeps the state of the last rule that mentioned it.
func classifyLinguist(rules []linguistRule, rel string) (generated, vendored bool) {
	rp := relPath{rel: rel}
	var gen, ven attrState
	for i := range rules {
		r := &rules[i]
		if !r.pat.matchPath(&rp, false) {
			continue
		}
		if r.generated != attrNone {
			gen = r.generated
		}
		if r.vendored != attrNone {
			ven = r.vendored
		}
	}
	return gen == attrSet, ven == attrSet
}
