package parse

import (
	"bytes"
	"regexp"
	"strings"
	"sync"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A line-level definition scan for a file too large to parse.
//
// WHEN. A text file over index.max_file_bytes is not parsed (a parse costs
// memory in proportion to the source), but its text is kept for full-text
// search and its definitions are read here, a line at a time, so that
// "where is X defined" has an answer for a generated or vendored file. A C or
// C++ file is parsed in pieces instead (pieces.go), and comes here only when
// it has no cut that keeps each piece within the limit.
//
// WHAT. One regular expression per language, matched against one line at a
// time, anchored at the line's indentation. A line that starts with a comment
// marker is not a definition. Nothing is inferred across lines: a definition
// whose name is on the line after its keyword is not found, and that is the
// price of not building a tree.
//
// HOW IT IS MARKED. Confidence is medium, the value for an extraction that is
// less than certain; the file's parse reason is model.ParseReasonOversized, so
// a reader can tell a scanned definition from a parsed one. A scanned
// definition has no end beyond its own line and no calls attributed to it.
type scanRule struct {
	re *regexp.Regexp
	// kinds maps the keyword (capture 1) to the symbol kind.
	kinds map[string]model.EntityKind
	// comment is the line comment marker(s) a definition line may not start with.
	comment []string
}

func scanKinds(pairs ...any) map[string]model.EntityKind {
	m := make(map[string]model.EntityKind, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		m[pairs[i].(string)] = pairs[i+1].(model.EntityKind)
	}
	return m
}

const (
	scanMods  = `(?:(?:public|private|protected|internal|static|final|abstract|async|override|virtual|sealed|partial|open|export|default|pub(?:\([a-z]+\))?|unsafe|extern|const|inline|suspend|data|readonly)\s+)*`
	scanIdent = `([A-Za-z_$][A-Za-z0-9_$]*)`
)

// scanRules compiles its expressions on first use (see internal/relazy).
var scanRules = sync.OnceValue(func() map[string]scanRule {
	return map[string]scanRule{
		"go": {
			re:      regexp.MustCompile(`^(func)\s+(?:\([^)]*\)\s*)?` + scanIdent + `|^(type)\s+` + scanIdent),
			kinds:   scanKinds("func", model.KindFunction, "type", model.KindClass),
			comment: []string{"//"},
		},
		"python": {
			re:      regexp.MustCompile(`^\s*(?:async\s+)?(def|class)\s+` + scanIdent),
			kinds:   scanKinds("def", model.KindFunction, "class", model.KindClass),
			comment: []string{"#"},
		},
		"javascript": jsRule(),
		"typescript": jsRule(),
		"tsx":        jsRule(),
		"jsx":        jsRule(),
		"java":       braceRule("class|interface|enum|record"),
		"kotlin": {
			re:      regexp.MustCompile(`^\s*` + scanMods + `(fun|class|interface|object)\s+(?:<[^>]*>\s*)?(?:[A-Za-z_][A-Za-z0-9_.]*\.)?` + scanIdent),
			kinds:   scanKinds("fun", model.KindFunction, "class", model.KindClass, "interface", model.KindInterface, "object", model.KindClass),
			comment: []string{"//", "*"},
		},
		"c_sharp": braceRule("class|interface|struct|enum|record"),
		"rust": {
			re:      regexp.MustCompile(`^\s*` + scanMods + `(fn|struct|enum|trait|mod)\s+` + scanIdent),
			kinds:   scanKinds("fn", model.KindFunction, "struct", model.KindClass, "enum", model.KindClass, "trait", model.KindInterface, "mod", model.KindPackage),
			comment: []string{"//"},
		},
		"ruby": {
			re:      regexp.MustCompile(`^\s*(def|class|module)\s+(?:self\.)?` + scanIdent),
			kinds:   scanKinds("def", model.KindFunction, "class", model.KindClass, "module", model.KindPackage),
			comment: []string{"#"},
		},
		"php": {
			re:      regexp.MustCompile(`^\s*` + scanMods + `(function|class|interface|trait)\s+&?` + scanIdent),
			kinds:   scanKinds("function", model.KindFunction, "class", model.KindClass, "interface", model.KindInterface, "trait", model.KindInterface),
			comment: []string{"//", "#", "*"},
		},
		"swift": {
			re:      regexp.MustCompile(`^\s*` + scanMods + `(func|class|struct|enum|protocol|actor)\s+` + scanIdent),
			kinds:   scanKinds("func", model.KindFunction, "class", model.KindClass, "struct", model.KindClass, "enum", model.KindClass, "protocol", model.KindInterface, "actor", model.KindClass),
			comment: []string{"//", "*"},
		},
		"lua": {
			re:      regexp.MustCompile(`^\s*(?:local\s+)?(function)\s+(?:[A-Za-z_][A-Za-z0-9_]*[.:])*` + scanIdent),
			kinds:   scanKinds("function", model.KindFunction),
			comment: []string{"--"},
		},
		"c":   cRule(),
		"cpp": cRule(),
	}
})

func jsRule() scanRule {
	return scanRule{
		re:      regexp.MustCompile(`^\s*` + scanMods + `(function\*?|class|interface|enum)\s+` + scanIdent),
		kinds:   scanKinds("function", model.KindFunction, "function*", model.KindFunction, "class", model.KindClass, "interface", model.KindInterface, "enum", model.KindClass),
		comment: []string{"//", "*"},
	}
}

func braceRule(types string) scanRule {
	return scanRule{
		re:      regexp.MustCompile(`^\s*` + scanMods + `(` + types + `)\s+` + scanIdent),
		kinds:   scanKinds("class", model.KindClass, "interface", model.KindInterface, "enum", model.KindClass, "record", model.KindClass, "struct", model.KindClass),
		comment: []string{"//", "*"},
	}
}

func cRule() scanRule {
	return scanRule{
		re:      regexp.MustCompile(`^\s*(?:typedef\s+)?(struct|class|enum|union|namespace)\s+` + scanIdent),
		kinds:   scanKinds("struct", model.KindClass, "class", model.KindClass, "enum", model.KindClass, "union", model.KindClass, "namespace", model.KindPackage),
		comment: []string{"//", "*", "#"},
	}
}

// ScanDefinitions reads the definitions of src line by line, for a file too
// large to parse. The language is the one the walk decided; one with no rule
// yields nothing. path forms each symbol's FQN as a parser does.
func ScanDefinitions(path, language string, src []byte) []model.Symbol {
	rule, ok := scanRules()[language]
	if !ok {
		return nil
	}
	var out []model.Symbol
	line := 0
	for len(src) > 0 {
		var text []byte
		if i := bytes.IndexByte(src, '\n'); i >= 0 {
			text, src = src[:i], src[i+1:]
		} else {
			text, src = src, nil
		}
		line++
		if len(text) > 400 {
			// A minified line is not a definition line, and matching a
			// regular expression against it is the cost this avoids.
			continue
		}
		trimmed := strings.TrimSpace(string(text))
		if trimmed == "" || commentLine(trimmed, rule.comment) {
			continue
		}
		m := rule.re.FindStringSubmatch(string(text))
		if m == nil {
			if language == "c" || language == "cpp" {
				if name := cFunctionDefinitionLine(trimmed, text, src); name != "" {
					out = append(out, model.Symbol{
						Kind:       model.KindFunction,
						Name:       name,
						FQN:        model.DefaultFQN(path, name),
						Range:      model.Range{Start: model.Position{Line: line, Col: 0}, End: model.Position{Line: line, Col: len(text)}},
						Confidence: model.ConfidenceMedium,
						Source:     model.SourceSourceCode,
						Exported:   isExported(name),
					})
				}
			}
			continue
		}
		// The regexp may carry two alternatives (Go): the first non-empty
		// keyword and the name that follows it.
		kw, name := "", ""
		for i := 1; i+1 < len(m); i += 2 {
			if m[i] != "" {
				kw, name = m[i], m[i+1]
				break
			}
		}
		if len(m) == 3 {
			kw, name = m[1], m[2]
		}
		kind, ok := rule.kinds[kw]
		if !ok || name == "" {
			continue
		}
		indent := len(text) - len(bytes.TrimLeft(text, " \t"))
		out = append(out, model.Symbol{
			Kind:       kind,
			Name:       name,
			FQN:        model.DefaultFQN(path, name),
			Range:      model.Range{Start: model.Position{Line: line, Col: indent}, End: model.Position{Line: line, Col: len(text)}},
			Confidence: model.ConfidenceMedium,
			Source:     model.SourceSourceCode,
			Exported:   isExported(name),
		})
	}
	return out
}

// cFuncHead is a C or C++ function head written at the margin: at least one
// word of return type (with pointers or references), the name, and a
// parameter list that closes on the line, optionally followed by `const`,
// `noexcept` and an opening brace.
var cFuncHead = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^((?:[A-Za-z_][A-Za-z0-9_:<>,]*[\s\*&]+)+)([A-Za-z_][A-Za-z0-9_]*)\s*\([^;{}]*\)\s*(?:const\s*)?(?:noexcept\s*)?(\{)?\s*$`)
})

// cStatementWords never start a function head.
var cHeadStopWords = map[string]bool{
	"return": true, "if": true, "else": true, "while": true, "for": true, "switch": true,
	"case": true, "do": true, "goto": true, "typedef": true, "using": true, "static": true,
	"new": true, "delete": true, "throw": true, "sizeof": true,
}

// cFunctionDefinitionLine returns the name a line defines when it is the head
// of a C or C++ function definition at the margin: `MA_API ma_result
// ma_init(ma_log* p)` followed by a line that opens the body, or a head that
// opens it itself. A prototype ends in `;` and is not one; nor is a static
// function, which no other file can call, nor a line indented into a body.
// rest is the source after the line.
func cFunctionDefinitionLine(trimmed string, text, rest []byte) string {
	if len(text) == 0 || text[0] == ' ' || text[0] == '\t' || text[0] == '#' {
		return ""
	}
	m := cFuncHead().FindStringSubmatch(trimmed)
	if m == nil {
		return ""
	}
	head := strings.Fields(strings.NewReplacer("*", " ", "&", " ").Replace(m[1]))
	if len(head) == 0 || cHeadStopWords[head[0]] {
		return ""
	}
	if m[3] == "" {
		next := rest
		if i := bytes.IndexByte(next, '\n'); i >= 0 {
			next = next[:i]
		}
		if !bytes.HasPrefix(bytes.TrimSpace(next), []byte("{")) {
			return ""
		}
	}
	return m[2]
}

func commentLine(trimmed string, markers []string) bool {
	for _, c := range markers {
		if strings.HasPrefix(trimmed, c) {
			return true
		}
	}
	return false
}
