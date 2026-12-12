// Package codeowners reads a CODEOWNERS file and says who it names for a path.
//
// It reads both dialects. The GitHub one is a list of "pattern owner..."
// rules where the last rule that matches a path wins. The GitLab one adds
// [Section] headers (optionally ^[Section] for an optional section, with an
// optional [N] approval count and default owners after the header); the last
// match is taken per section, and a path is owned by the union of what each
// section names.
//
// "Required" means owners whose approval the file asks for: everything except
// owners that only come from an optional ^[Section].
package codeowners

import (
	"path"
	"regexp"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// maxFileBytes caps how much of a CODEOWNERS file is read.
const maxFileBytes = 3 << 20

// candidates are the places a CODEOWNERS file is looked for, first found wins
// (the order GitHub documents; GitLab's root and docs entries are the same).
var candidates = []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS", ".gitlab/CODEOWNERS"}

type rule struct {
	re      *regexp.Regexp
	dirOnly bool
	owners  []string
}

type section struct {
	optional bool
	rules    []rule
}

// File is a parsed CODEOWNERS file.
type File struct {
	sections []section
}

// Match is who a file names for one path.
type Match struct {
	// Owners is every owner named, in file order, without duplicates.
	Owners []string
	// Required is Owners minus those named only by optional sections.
	Required []string
}

// Load reads the first CODEOWNERS file under repoRoot. It returns nil when the
// repository has none or it cannot be read as a regular file.
func Load(repoRoot string) *File {
	if repoRoot == "" {
		return nil
	}
	for _, c := range candidates {
		data, _, err := security.ReadFileContained(repoRoot, c, security.WithMaxBytes(maxFileBytes))
		if err == nil {
			return Parse(data)
		}
	}
	return nil
}

// Parse reads CODEOWNERS text.
func Parse(data []byte) *File {
	f := &File{sections: []section{{}}}
	var defaults []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if h, ok := sectionHeader(line); ok {
			f.sections = append(f.sections, section{optional: h.optional})
			defaults = h.owners
			continue
		}
		fields := strings.Fields(line)
		var owners []string
		for _, w := range fields[1:] {
			if strings.HasPrefix(w, "#") {
				break
			}
			owners = append(owners, w)
		}
		cur := &f.sections[len(f.sections)-1]
		if len(f.sections) > 1 && len(owners) == 0 {
			owners = defaults
		}
		re, dirOnly := compile(fields[0])
		cur.rules = append(cur.rules, rule{re: re, dirOnly: dirOnly, owners: owners})
	}
	return f
}

type header struct {
	optional bool
	owners   []string
}

// sectionHeader recognises "[Name]", "^[Name]", "[Name][2]" and a trailing
// default-owner list.
func sectionHeader(line string) (header, bool) {
	var h header
	if strings.HasPrefix(line, "^") {
		h.optional = true
		line = line[1:]
	}
	if !strings.HasPrefix(line, "[") {
		return h, false
	}
	end := strings.Index(line, "]")
	if end < 0 {
		return h, false
	}
	rest := line[end+1:]
	if strings.HasPrefix(rest, "[") {
		if e := strings.Index(rest, "]"); e >= 0 {
			rest = rest[e+1:]
		}
	}
	for _, w := range strings.Fields(rest) {
		if strings.HasPrefix(w, "#") {
			break
		}
		h.owners = append(h.owners, w)
	}
	return h, true
}

// compile turns a gitignore-style pattern into a matcher for a path prefix.
func compile(p string) (*regexp.Regexp, bool) {
	dirOnly := strings.HasSuffix(p, "/")
	p = strings.TrimSuffix(p, "/")
	anchored := strings.Contains(p, "/")
	p = strings.TrimPrefix(p, "/")
	var b strings.Builder
	b.WriteString("^")
	if !anchored {
		b.WriteString("(?:.*/)?")
	}
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case '*':
			if i+1 < len(p) && p[i+1] == '*' {
				i++
				if i+1 < len(p) && p[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '\\':
			if i+1 < len(p) {
				i++
				b.WriteString(regexp.QuoteMeta(string(p[i])))
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String()), dirOnly
}

func (r rule) matches(p string) bool {
	// A rule that matches a directory owns everything under it, so test each
	// directory prefix and, unless the rule is directory-only, the path itself.
	parts := strings.Split(p, "/")
	for i := 1; i <= len(parts); i++ {
		if i == len(parts) && r.dirOnly {
			break
		}
		if r.re.MatchString(strings.Join(parts[:i], "/")) {
			return true
		}
	}
	return false
}

// Match returns the owners the file names for a repository-relative path.
func (f *File) Match(p string) Match {
	var m Match
	if f == nil {
		return m
	}
	p = strings.TrimPrefix(path.Clean(strings.ReplaceAll(p, "\\", "/")), "/")
	seen, seenReq := map[string]bool{}, map[string]bool{}
	for _, s := range f.sections {
		for i := len(s.rules) - 1; i >= 0; i-- {
			r := s.rules[i]
			if !r.matches(p) {
				continue
			}
			for _, o := range r.owners {
				if !seen[o] {
					seen[o] = true
					m.Owners = append(m.Owners, o)
				}
				if !s.optional && !seenReq[o] {
					seenReq[o] = true
					m.Required = append(m.Required, o)
				}
			}
			break
		}
	}
	return m
}

// Union is the owners and required owners across several paths.
func (f *File) Union(paths []string) Match {
	var out Match
	seen, seenReq := map[string]bool{}, map[string]bool{}
	for _, p := range paths {
		m := f.Match(p)
		for _, o := range m.Owners {
			if !seen[o] {
				seen[o] = true
				out.Owners = append(out.Owners, o)
			}
		}
		for _, o := range m.Required {
			if !seenReq[o] {
				seenReq[o] = true
				out.Required = append(out.Required, o)
			}
		}
	}
	return out
}
