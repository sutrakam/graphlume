package infer

import (
	"path"
	"sort"
	"strings"
)

// GroupBy is how a language's files fall into incremental groups: the files
// that can change each other's resolution without an import edge between
// them, and so are resolved again together when one of them changes what it
// defines.
type GroupBy uint8

const (
	// GroupFile: every file is its own group. What a file sees from another
	// it names in an import, which the import rule already follows.
	GroupFile GroupBy = iota

	// GroupPackageDir: the files of one directory are one package and see
	// each other's definitions unqualified (Go; Java and Kotlin, whose
	// declared package the resolver reads as the directory, see
	// LanguageSpec.PackageIsDirectory).
	GroupPackageDir

	// GroupNamespace: the files declaring one namespace see each other's
	// types without a using directive, wherever they sit (C#). The group is
	// read from the file's text with DeclaredNamespaces.
	GroupNamespace
)

// IncrementalGroup is the group of a path, named by the language its
// extension selects: "package:<dir>" for a directory package, "file:<path>"
// for a language whose files stand alone, and "" for a language grouped by a
// declared namespace, which the path does not state (GroupsByNamespace; the
// caller reads the file with DeclaredNamespaces).
func (s *Specs) IncrementalGroup(filePath string) string {
	switch s.For(languageOfPath(filePath)).Group {
	case GroupPackageDir:
		return "package:" + path.Dir(filePath)
	case GroupNamespace:
		return ""
	default:
		return "file:" + filePath
	}
}

// GroupsByNamespace reports whether a path's group is the namespace its text
// declares rather than anything its path says.
func (s *Specs) GroupsByNamespace(filePath string) bool {
	return s.For(languageOfPath(filePath)).Group == GroupNamespace
}

// DeclaredNamespaces is the groups a C# source declares: one
// "namespace:<name>" per namespace, nested blocks joined with '.', sorted and
// without repeats. A file that declares none is in the global namespace,
// "namespace:". Comments, strings and character literals are skipped, so a
// commented-out declaration does not count.
func DeclaredNamespaces(src string) []string {
	type open struct {
		name  string
		depth int // brace depth inside the block; -1 for a file-scoped one
	}
	var stack []open
	seen := map[string]struct{}{}
	depth := 0
	full := func() string {
		parts := make([]string, 0, len(stack))
		for _, o := range stack {
			parts = append(parts, o.name)
		}
		return strings.Join(parts, ".")
	}
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		switch {
		case c == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && src[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				i = n
			} else {
				i += end + 4
			}
		case c == '@' && i+1 < n && src[i+1] == '"':
			i += 2
			for i < n {
				if src[i] == '"' {
					if i+1 < n && src[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
		case c == '"' || c == '\'':
			i++
			for i < n && src[i] != c && src[i] != '\n' {
				if src[i] == '\\' {
					i++
				}
				i++
			}
			i++
		case c == '{':
			depth++
			i++
		case c == '}':
			depth--
			for len(stack) > 0 && stack[len(stack)-1].depth > depth {
				stack = stack[:len(stack)-1]
			}
			i++
		case isIdentStart(c):
			j := i
			for j < n && isIdentPart(src[j]) {
				j++
			}
			word := src[i:j]
			i = j
			if word != "namespace" {
				continue
			}
			k := i
			for k < n && (isIdentPart(src[k]) || src[k] == '.' || src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
				k++
			}
			name := strings.Join(strings.Fields(src[i:k]), "")
			if name == "" || k >= n || (src[k] != '{' && src[k] != ';') {
				continue
			}
			if src[k] == ';' {
				stack = append(stack, open{name: name, depth: -1})
				i = k + 1
			} else {
				stack = append(stack, open{name: name, depth: depth + 1})
				depth++
				i = k + 1
			}
			seen["namespace:"+full()] = struct{}{}
		default:
			i++
		}
	}
	if len(seen) == 0 {
		return []string{"namespace:"}
	}
	out := make([]string, 0, len(seen))
	for g := range seen {
		out = append(out, g)
	}
	sort.Strings(out)
	return out
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}
