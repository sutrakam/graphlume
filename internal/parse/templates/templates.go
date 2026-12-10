// Package templates reads the expressions a view template evaluates and names
// the identifiers they use, so a method that only a template calls is not
// reported as unused.
//
// A template is code in a small language embedded in markup: an Angular
// component's `{{ save() }}`, a Rails view's `<%= format_price(item) %>`, a
// Phoenix `{@user}`, a Razor `@Model.Title`, a Blade `{{ $title }}`. The
// symbols those expressions name are defined in another file (the component
// class, the helper, the page model, the controller) and nothing there calls
// them, so call analysis alone finds the definition unused.
//
// Every extractor here is precision-weighted. It reads only the spans the
// template language marks as code, drops what the expression itself declares
// (loop variables, block parameters, pipes), and reports an owning type only
// where the file's name or an explicit directive proves it. An identifier it
// cannot attribute is reported without an owner, never with a guessed one.
package templates

import (
	"path/filepath"
	"strings"
)

// Use kinds.
const (
	// KindCall is an identifier followed by an argument list.
	KindCall = "call"
	// KindMember is a bare name read from the owning type: an Angular
	// component property, a Razor page model property.
	KindMember = "member"
	// KindVar is a value the controller or view hands to the template: a
	// Blade `$title`, a Phoenix `@user`, a Rails `@item`. It names no symbol;
	// it is reported so a caller can see what the template expects.
	KindVar = "var"
)

// Use is one identifier a template expression uses.
type Use struct {
	// Name is the identifier as written, without a sigil.
	Name string
	// Kind is KindCall, KindMember or KindVar.
	Kind string
	// Owner names the type or module the template belongs to, taken from the
	// file's path or an explicit directive. Empty when nothing proves it.
	Owner string
	// Typed is true when Owner is where Name is looked up: the identifier is a
	// member of that type. It is false when Owner only says which type the
	// template serves, as for a Rails helper, which lives in a module.
	Typed bool
	// Line is 1-based; Col is the 0-based byte column of the first byte.
	Line, Col int
}

// For returns the uses in a template, choosing the extractor from the file
// name. A file that is not a known template yields nothing.
func For(path string, src []byte) []Use {
	base := strings.ToLower(filepath.Base(path))
	switch {
	case strings.HasSuffix(base, ".component.html"):
		return Angular(path, src)
	case strings.HasSuffix(base, ".erb"):
		return ERB(path, src)
	case strings.HasSuffix(base, ".heex"):
		return HEEx(path, src)
	case strings.HasSuffix(base, ".cshtml") || strings.HasSuffix(base, ".razor"):
		return Razor(path, src)
	case strings.HasSuffix(base, ".blade.php"):
		return Blade(path, src)
	case strings.HasSuffix(base, ".gotmpl"):
		return GoTemplate(path, src)
	case strings.HasSuffix(base, ".hbs") || strings.HasSuffix(base, ".handlebars"):
		return Handlebars(path, src)
	}
	return nil
}

// Handles reports whether For reads a file with this name.
func Handles(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	for _, s := range []string{".component.html", ".erb", ".heex", ".cshtml", ".razor", ".blade.php", ".gotmpl", ".hbs", ".handlebars"} {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	return false
}

// lineCol maps a byte offset to a 1-based line and 0-based column.
func lineCol(src []byte, off int) (int, int) {
	if off > len(src) {
		off = len(src)
	}
	line, start := 1, 0
	for i := 0; i < off; i++ {
		if src[i] == '\n' {
			line++
			start = i + 1
		}
	}
	return line, off - start
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentByte(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

// camel turns snake_case or kebab-case into PascalCase.
func camel(s string) string {
	var b strings.Builder
	up := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' || c == '-' || c == '.' {
			up = true
			continue
		}
		if up && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		up = false
		b.WriteByte(c)
	}
	return b.String()
}

// stem is the file name without any of its extensions.
func stem(path string) string {
	base := filepath.Base(path)
	if i := strings.IndexByte(base, '.'); i > 0 {
		return base[:i]
	}
	return base
}

func keywordSet(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// scanSpan reports the identifiers of one expression. base is the offset of
// expr[0] in src. Which bytes may precede or follow an identifier for it to be
// a free name is the language's call, so the rules arrive as a config.
type scanCfg struct {
	keywords map[string]bool
	// sigil is a byte that may open a name and is not part of it ($ or @); 0
	// when names carry none.
	sigil byte
	// wantSigil: only sigil-prefixed names are values (Blade, Elixir assigns).
	// A name without it is then a call or nothing.
	wantSigil bool
	// memberOps are the strings after which a name belongs to another value
	// and is skipped: ".", "->", "::".
	memberOps []string
	// keyColon skips `name:` (a hash or keyword key) and `:name` (a symbol).
	keyColon bool
}

type token struct {
	name  string
	off   int
	sig   bool
	call  bool
	after int
}

func (c scanCfg) tokens(expr string) []token {
	var out []token
	n := len(expr)
	for i := 0; i < n; {
		ch := expr[i]
		switch {
		case ch == '"' || ch == '\'' || ch == '`':
			i++
			for i < n && expr[i] != ch {
				if expr[i] == '\\' {
					i++
				}
				i++
			}
			i++
			continue
		case ch >= '0' && ch <= '9':
			for i < n && (isIdentByte(expr[i]) || expr[i] == '.') {
				i++
			}
			continue
		case isIdentStart(ch) || (c.sigil != 0 && ch == c.sigil && i+1 < n && isIdentStart(expr[i+1])):
			start := i
			sig := false
			if ch == c.sigil && c.sigil != 0 {
				sig = true
				i++
			}
			ns := i
			for i < n && isIdentByte(expr[i]) {
				i++
			}
			name := expr[ns:i]
			if c.preceded(expr, start) {
				continue
			}
			j := i
			for j < n && (expr[j] == ' ' || expr[j] == '\t') {
				j++
			}
			call := j < n && expr[j] == '('
			if c.keyColon && j < n && expr[j] == ':' && (j+1 >= n || expr[j+1] != ':') {
				continue
			}
			if c.keyColon && start > 0 && expr[start-1] == ':' && !sig {
				continue
			}
			out = append(out, token{name: name, off: ns, sig: sig, call: call, after: j})
		default:
			i++
		}
	}
	return out
}

func (c scanCfg) preceded(expr string, start int) bool {
	j := start
	for j > 0 && (expr[j-1] == ' ' || expr[j-1] == '\t') {
		j--
	}
	for _, op := range c.memberOps {
		if strings.HasSuffix(expr[:j], op) {
			// `a ... b` is not a member access, `?.` and `->` are.
			return true
		}
	}
	return false
}
