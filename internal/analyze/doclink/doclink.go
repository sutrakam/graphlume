package doclink

import (
	"path/filepath"
	"regexp"
	"strings"
)

// DocMention represents a backticked symbol identifier discovered in a document.
type DocMention struct {
	SymbolName string
	FilePath   string
	Line       int
}

var backtickPattern = regexp.MustCompile("`([A-Za-z_][A-Za-z0-9_.]*)`")

// IsDocFile reports whether path is a documentation, README, or ADR file.
func IsDocFile(relPath string) bool {
	norm := filepath.ToSlash(relPath)
	lower := strings.ToLower(norm)
	if !strings.HasSuffix(lower, ".md") && !strings.HasSuffix(lower, ".markdown") {
		return false
	}
	base := filepath.Base(lower)
	if strings.HasPrefix(base, "readme") || strings.HasPrefix(base, "architecture") {
		return true
	}
	return strings.HasPrefix(lower, "docs/") ||
		strings.HasPrefix(lower, "doc/") ||
		strings.HasPrefix(lower, "adr/") ||
		strings.Contains(lower, "/docs/") ||
		strings.Contains(lower, "/doc/") ||
		strings.Contains(lower, "/adr/")
}

// ExtractMentions scans markdown text for backticked code identifiers.
func ExtractMentions(filePath string, text []byte) []DocMention {
	var mentions []DocMention
	lines := strings.Split(string(text), "\n")
	for lineIdx, line := range lines {
		matches := backtickPattern.FindAllStringSubmatch(line, -1)
		for _, m := range matches {
			if len(m) > 1 {
				ident := m[1]
				// Filter out common prose words, markdown syntax, or short keywords
				if len(ident) >= 3 && !isStopWord(ident) {
					mentions = append(mentions, DocMention{
						SymbolName: ident,
						FilePath:   filePath,
						Line:       lineIdx + 1,
					})
				}
			}
		}
	}
	return mentions
}

func isStopWord(s string) bool {
	switch strings.ToLower(s) {
	case "true", "false", "null", "nil", "undefined", "string", "int", "bool", "void", "return", "const", "var", "let", "function", "class", "import", "export", "type", "interface", "struct", "error":
		return true
	default:
		return false
	}
}

// RefKind says what a backticked reference in a document points at.
type RefKind string

const (
	// RefSymbol is a code-shaped name: it should match a definition.
	RefSymbol RefKind = "symbol"
	// RefPath is a repository path: it should match a file or a directory.
	RefPath RefKind = "path"
)

// Ref is one backticked reference a document makes to the code or the tree.
type Ref struct {
	Kind RefKind
	Text string
	Line int
}

var (
	spanPattern = regexp.MustCompile("`([^`\n]+)`")
	namePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)
	pathPattern = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.@+-]*(/[A-Za-z0-9_.@+-]+)*/?$`)
)

// ExtractRefs reads the code spans in a document outside fenced blocks and
// returns the ones that make a checkable claim: a code-shaped name, or a
// repository path. Plain words (`config`, `index`), commands, URLs, globs and
// placeholders are prose and are left out, so a reference the check cannot
// judge is never reported as wrong.
func ExtractRefs(text []byte) []Ref {
	var refs []Ref
	fenced := false
	for i, line := range strings.Split(string(text), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		for _, m := range spanPattern.FindAllStringSubmatch(line, -1) {
			span := strings.TrimSpace(m[1])
			span = strings.TrimSuffix(span, "()")
			switch {
			case IsPathShaped(span):
				refs = append(refs, Ref{Kind: RefPath, Text: span, Line: i + 1})
			case IsCodeShaped(span):
				refs = append(refs, Ref{Kind: RefSymbol, Text: span, Line: i + 1})
			}
		}
	}
	return refs
}

// IsCodeShaped reports whether s looks like a name defined in code: a
// qualified name (a.B), or one with an inner capital (getUser, UserStore) or an
// underscore (get_user). A lone lowercase word is prose.
func IsCodeShaped(s string) bool {
	if len(s) < 3 || !namePattern.MatchString(s) {
		return false
	}
	if isStopWord(s) {
		return false
	}
	last := s
	if i := strings.LastIndex(s, "."); i >= 0 {
		last = s[i+1:]
		if last == "" || strings.HasPrefix(last, "_") && len(last) == 1 {
			return false
		}
		// a.b where both halves are lowercase is a file name or a config path.
		if last == strings.ToLower(last) && !strings.Contains(last, "_") {
			return false
		}
	}
	if strings.Contains(last, "_") {
		return strings.Trim(last, "_") != "" && !isAllUpper(last)
	}
	for i, r := range last {
		if i > 0 && r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

func isAllUpper(s string) bool { return s == strings.ToUpper(s) }

// IsPathShaped reports whether s names a repository path: it has a directory
// separator and a file extension or a trailing slash, and it is not a URL, a
// glob, a placeholder or an absolute or home path.
func IsPathShaped(s string) bool {
	if strings.ContainsAny(s, "*?<>{}$ :\\|") || strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~") ||
		strings.HasPrefix(s, "../") || strings.Contains(s, "//") {
		return false
	}
	if !strings.Contains(s, "/") || !pathPattern.MatchString(s) {
		return false
	}
	if strings.HasSuffix(s, "/") {
		return true
	}
	return strings.Contains(filepath.Base(s), ".")
}
