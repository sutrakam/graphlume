package deps

import (
	"context"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/slice"
	"github.com/sutrakam/graphlume/pkg/model"
)

// readPackage reads one candidate's exported declarations. skipped counts
// the source files it left unread.
func readPackage(ctx context.Context, reg parse.Registry, c Candidate) (syms []Symbol, skipped int, err error) {
	switch c.Ecosystem {
	case EcosystemGo:
		return readGoPackage(ctx, reg, c)
	case EcosystemNPM:
		return readNPMPackage(ctx, reg, c)
	case EcosystemPyPI:
		return readPythonPackage(ctx, reg, c)
	}
	return nil, 0, fmt.Errorf("no reader for the %q ecosystem", c.Ecosystem)
}

// readGoPackage reads the non-test .go files of one package directory (a Go
// package is one directory; its subdirectories are other packages) and keeps
// the exported declarations: an exported name, and for a method or member an
// exported type too.
func readGoPackage(ctx context.Context, reg parse.Registry, c Candidate) ([]Symbol, int, error) {
	entries, err := os.ReadDir(c.Dir)
	if err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", c.ImportPath, err)
	}
	sub := strings.Trim(strings.TrimPrefix(c.ImportPath, c.Module), "/")
	var out []Symbol
	skipped := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		syms, ok := readSourceFile(ctx, reg, c.Dir, name, path.Join(sub, name), goDialect)
		if !ok {
			skipped++
			continue
		}
		out = append(out, syms...)
	}
	return dedupe(out), skipped, nil
}

// dialect is what differs between ecosystems once a file is parsed: which
// declarations a consumer of the package can reach, how the stored
// declaration line is tidied, and where a declaration's documentation is.
type dialect struct {
	// prepare reads what keep needs from the whole file, once.
	prepare func(lines []string) any
	// keep reports whether a declaration is part of the package's public
	// surface. file is what prepare returned.
	keep func(file any, lines []string, s model.Symbol, container string) bool
	// tidy rewrites a declaration line; nil keeps it as declaration made it.
	tidy func(string) string
	// docBelow reads documentation written under the declaration (a Python
	// docstring) instead of above it.
	docBelow bool
	// hashComments: "#" starts a comment, as "//" does in every dialect.
	hashComments bool
	// scope names the block a declaration the parser gave no container is
	// nested in (a TypeScript namespace); nil, or "", leaves it top-level.
	scope func(file any, s model.Symbol) string
}

var goDialect = dialect{
	keep: func(_ any, _ []string, s model.Symbol, container string) bool {
		return goExported(s.Name) && (container == "" || goExported(container))
	},
}

// readSourceFile reads and parses one file of a dependency, name relative to
// dir, and keeps the declarations d says are public; rel is the path the rows
// record. It refuses what the repository index would not hand an agent: a
// secret-bearing file, a generated one, a link or other non-regular file, one
// over the parser's size limit, and one the parser cannot read. ok is false
// for a refused file.
func readSourceFile(ctx context.Context, reg parse.Registry, dir, name, rel string, d dialect) ([]Symbol, bool) {
	if security.IsSecretBearingPath(rel) {
		return nil, false
	}
	p := reg.ForFile(name)
	if p == nil {
		return nil, false
	}
	src, _, err := security.ReadFileContained(dir, name, security.WithMaxBytes(parse.DefaultMaxSourceBytes))
	if err != nil {
		return nil, false
	}
	if slice.ClassifyFile(rel, int64(len(src)), src).Kind == "generated" {
		return nil, false
	}
	res, err := p.Parse(ctx, rel, src)
	if err != nil || res == nil || res.Status == parse.StatusFailed || res.Status == parse.StatusSkipped {
		return nil, false
	}
	lines := strings.Split(string(src), "\n")
	var file any
	if d.prepare != nil {
		file = d.prepare(lines)
	}
	out := make([]Symbol, 0, len(res.Symbols))
	for _, s := range res.Symbols {
		container := containerOf(s, rel)
		if container == "" && d.scope != nil {
			container = d.scope(file, s)
		}
		if !d.keep(file, lines, s, container) {
			continue
		}
		sig := declaration(lines, s.Range.Start.Line, s.Kind, d.hashComments)
		if d.tidy != nil {
			sig = d.tidy(sig)
		}
		if sig == "" {
			continue
		}
		doc := ""
		if d.docBelow {
			doc = docstringBelow(lines, s.Range.Start.Line)
		} else {
			doc = docAbove(lines, s.Range.Start.Line)
		}
		out = append(out, Symbol{
			Name:       s.Name,
			Container:  container,
			Kind:       string(s.Kind),
			Signature:  sig,
			Doc:        doc,
			File:       rel,
			Line:       s.Range.Start.Line,
			Confidence: model.ConfidenceHigh,
		})
	}
	return out, true
}

// containerOf reads the enclosing type from a symbol's FQN, which the parser
// writes as "<file>:<Container>.<Name>" for a member and leaves empty for a
// top-level declaration.
func containerOf(s model.Symbol, file string) string {
	q := strings.TrimPrefix(s.FQN, file+":")
	if q == s.FQN || !strings.HasSuffix(q, "."+s.Name) {
		return ""
	}
	return strings.TrimSuffix(q, "."+s.Name)
}

func goExported(name string) bool {
	r, _ := utf8.DecodeRuneInString(name)
	return unicode.IsUpper(r)
}

// dedupe drops declarations repeated across a package's files (the same
// function in a _linux.go and a _darwin.go file keeps one row) and orders
// what is left by container, name, file and line.
func dedupe(in []Symbol) []Symbol {
	sort.SliceStable(in, func(i, j int) bool {
		a, b := in[i], in[j]
		if a.Container != b.Container {
			return a.Container < b.Container
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	type key struct{ container, name, kind, sig string }
	seen := map[key]bool{}
	out := in[:0]
	for _, s := range in {
		k := key{s.Container, s.Name, s.Kind, s.Signature}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
	}
	return out
}

// Bounds of what one declaration stores.
const (
	maxDeclLines = 8
	maxDeclChars = 200
)

// declaration is a symbol's declaration as source writes it, from its first
// line: the lines a parameter list spans are joined, and it stops before a
// body, a trailing comment, or a variable's initialiser, so no code beyond
// the signature is kept. Secrets in it are redacted.
func declaration(lines []string, start int, kind model.EntityKind, hash bool) string {
	if start < 1 || start > len(lines) {
		return ""
	}
	window := lines[start-1 : min(len(lines), start-1+maxDeclLines)]
	if !hash {
		window = stripBlockComments(window)
	}
	var parts []string
	depth := 0
	for _, line := range window {
		text, d, done := scanDeclLine(strings.TrimSpace(line), depth, kind == model.KindVariable, hash)
		depth = d
		if text != "" {
			parts = append(parts, text)
		}
		if done || depth <= 0 {
			break
		}
	}
	sig := strings.Join(parts, " ")
	sig = strings.NewReplacer("( ", "(", " )", ")", ", )", ")", " ,", ",", "[ ", "[", " ]", "]").Replace(sig)
	sig = strings.TrimSpace(sig)
	return clipDecl(sig)
}

// clipDecl is s with its secrets redacted, cut to maxDeclChars characters
// with an ellipsis when it is longer. It is redacted before it is cut: a
// secret the cut goes through no longer looks like one, and its first
// characters would be kept.
func clipDecl(s string) string {
	if utf8.RuneCountInString(s) <= maxDeclChars {
		clean, _ := security.Redact(s)
		return clean
	}
	clean := security.RedactCutRunes(s, maxDeclChars-1)
	if utf8.RuneCountInString(clean) > maxDeclChars-1 {
		clean = string([]rune(clean)[:maxDeclChars-1])
	}
	return clean + "…"
}

// stripBlockComments removes /* */ comments, which may span lines (a JSDoc
// comment on one member of an inline object type), from the lines of one
// declaration. Quotes are tracked within a line so a "/*" in a string
// literal is kept.
func stripBlockComments(lines []string) []string {
	out := make([]string, len(lines))
	in := false
	for i, l := range lines {
		var b strings.Builder
		var quote byte
		for k := 0; k < len(l); k++ {
			c := l[k]
			switch {
			case in:
				if c == '*' && k+1 < len(l) && l[k+1] == '/' {
					in = false
					k++
				}
				continue
			case quote != 0:
				switch c {
				case '\\':
					b.WriteByte(c)
					if k+1 < len(l) {
						k++
						c = l[k]
					}
				case quote:
					quote = 0
				}
			case c == '"' || c == '\'' || c == '`':
				quote = c
			case c == '/' && k+1 < len(l) && l[k+1] == '*':
				in = true
				k++
				continue
			}
			b.WriteByte(c)
		}
		out[i] = b.String()
	}
	return out
}

// scanDeclLine returns the part of one line that belongs to a declaration,
// the bracket depth after it, and whether the declaration ended on it: at a
// body's "{" or, for a variable, an "=" outside brackets. A comment ("//",
// "/*", and "#" where hash is set) ends the line's contribution. Quotes are
// tracked so a brace or a "//" inside a string literal does not cut it.
func scanDeclLine(line string, depth int, variable, hash bool) (string, int, bool) {
	var quote rune
	for i, r := range line {
		if quote != 0 {
			if r == quote && (quote == '`' || i == 0 || line[i-1] != '\\') {
				quote = 0
			}
			continue
		}
		switch r {
		case '"', '\'', '`':
			quote = r
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case '{':
			if depth == 0 {
				return strings.TrimSpace(line[:i]), depth, true
			}
		case '/':
			if strings.HasPrefix(line[i:], "//") || strings.HasPrefix(line[i:], "/*") {
				return strings.TrimSpace(line[:i]), depth, false
			}
		case '#':
			if hash {
				return strings.TrimSpace(line[:i]), depth, false
			}
		case '=':
			if variable && depth == 0 && isAssign(line, i) {
				return strings.TrimSpace(line[:i]), depth, true
			}
		}
	}
	return line, depth, false
}

// isAssign reports whether the "=" at i is an assignment, not part of
// "==", "!=", "<=", ">=" or ":=" (":=" never starts a declaration line).
func isAssign(line string, i int) bool {
	if i+1 < len(line) && line[i+1] == '=' {
		return false
	}
	if i > 0 && strings.ContainsRune("=!<>:", rune(line[i-1])) {
		return false
	}
	return true
}

// goDirective matches a Go comment directive (//go:generate, //nolint:x,
// //export f, //line f:1), which is a comment line and not documentation.
var goDirective = regexp.MustCompile(`^//(go:|line |export |extern |[a-z0-9]+:[a-z0-9])`)

// docAbove is the first line of the comment written directly above line
// start (1-based): a run of "//" lines, or a "/* */" block ending on the
// line above. Directives are skipped. Secrets in it are redacted.
func docAbove(lines []string, start int) string {
	i := start - 2
	if i < 0 || i >= len(lines) {
		return ""
	}
	var block []string
	trimmed := strings.TrimSpace(lines[i])
	switch {
	case strings.HasPrefix(trimmed, "//"):
		for ; i >= 0; i-- {
			t := strings.TrimSpace(lines[i])
			if !strings.HasPrefix(t, "//") {
				break
			}
			if goDirective.MatchString(t) {
				continue
			}
			block = append([]string{strings.TrimPrefix(t, "//")}, block...)
		}
	case strings.HasSuffix(trimmed, "*/"):
		for ; i >= 0 && i > start-2-maxDocBlockLines; i-- {
			t := strings.TrimSpace(lines[i])
			block = append([]string{t}, block...)
			if strings.HasPrefix(t, "/*") {
				break
			}
		}
	}
	for _, l := range block {
		l = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(l, "/**"), "/*"), "*/"))
		l = strings.TrimSpace(strings.TrimPrefix(l, "*"))
		if l == "" {
			continue
		}
		return clipDecl(l)
	}
	return ""
}

// maxDocBlockLines bounds how far up a block comment is followed.
const maxDocBlockLines = 64
