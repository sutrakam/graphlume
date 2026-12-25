package parse

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/langdetect"
	"github.com/sutrakam/graphlume/internal/parse/templates"
	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// embeddingLanguages are the host grammars whose files can carry another
// language: an .mdx file is markdown with JavaScript modules in it, an .html page
// has scripts in it, a .razor or .cshtml file is HTML with C# in it. The file
// name decides which files do. A .sql file is read again as text, for the
// statements its grammar has no rule for (lang_sql_text.go).
var embeddingLanguages = map[string]bool{"markdown": true, "html": true, "sql": true}

// embeddedParser reads the code embedded in a markup file and adds what it
// declares and uses to the host language's own result, the way sfcParser does
// for a single-file component. A file whose name does not mark an embedding is
// returned untouched.
type embeddedParser struct {
	Parser
	registry *registry
}

func (p *embeddedParser) Parse(ctx context.Context, path string, src []byte) (*Result, error) {
	res, err := p.Parser.Parse(ctx, path, src)
	if err != nil || res == nil || len(src) == 0 {
		return res, err
	}
	// The mark is blanked in place, so the embedded scanners see the same
	// columns on line 1 as in a file without it.
	src = langdetect.BlankBOM(src)
	if res.Language == "sql" {
		addTransactSQL(res, normalizeLoneCR(src))
		return res, nil
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm", ".xhtml":
		return res, p.page(ctx, path, normalizeLoneCR(src), res)
	case ".mdx":
		return res, p.mdx(ctx, path, normalizeLoneCR(src), res)
	case ".razor", ".cshtml":
		return res, p.razor(ctx, path, normalizeLoneCR(src), res)
	}
	return res, nil
}

// blankedCopy is src with every byte but the line breaks replaced by a space,
// so what is copied back into it keeps its line and column.
func blankedCopy(src []byte) []byte {
	out := make([]byte, len(src))
	for i, c := range src {
		if c == '\n' {
			out[i] = c
		} else {
			out[i] = ' '
		}
	}
	return out
}

// mdx parses the ES module lines of an MDX file: a block of lines starting
// with `import` or `export` at the left margin, outside a fenced code block,
// running to the next blank line. Everything else is blanked, so the result
// is positioned in the file as written.
func (p *embeddedParser) mdx(ctx context.Context, path string, src []byte, res *Result) error {
	esm := blankedCopy(src)
	found, fenced, inBlock := false, false, false
	for off := 0; off < len(src); {
		end := bytes.IndexByte(src[off:], '\n')
		next := len(src)
		if end >= 0 {
			next = off + end + 1
		}
		line := src[off:next]
		trim := bytes.TrimSpace(line)
		switch {
		case bytes.HasPrefix(trim, []byte("```")) || bytes.HasPrefix(trim, []byte("~~~")):
			fenced, inBlock = !fenced, false
		case fenced:
		case len(trim) == 0:
			inBlock = false
		case bytes.HasPrefix(line, []byte("import ")) || bytes.HasPrefix(line, []byte("export ")) ||
			bytes.HasPrefix(line, []byte("import{")) || bytes.HasPrefix(line, []byte("export{")):
			inBlock = true
		}
		if inBlock && !fenced {
			copy(esm[off:next], line)
			found = true
		}
		off = next
	}
	if !found {
		return nil
	}
	inner := p.registry.sfcDelegate("tsx")
	if inner == nil {
		return nil
	}
	sub, err := inner.Parse(ctx, path, esm)
	if err != nil {
		return err
	}
	if sub != nil {
		mergeShifted(res, sub, blockShift{})
		res.Symbols = dropShadowedBindings(res.Symbols)
	}
	return nil
}

// inlineHandler is an event attribute of an element: onclick="load(1)". Group 1
// is the value.
var inlineHandler = relazy.New(`(?i)\son[a-z]+\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// scriptSource and scriptType read the attributes of a script element that
// decide whether its body is a script of the page.
var (
	scriptSource = relazy.New(`(?i)(?:^|\s)src\s*=`)
	scriptType   = relazy.New(`(?i)(?:^|\s)type\s*=\s*["']?\s*([^"'\s>]*)`)
	templateMark = relazy.New(`\{\{|\{%|<%|<\?(?:php|=)`)
)

// page parses the inline scripts of an HTML page: what a page's own scripts
// define and call, and the functions its event attributes call. A script element with
// a src has no body of its own, one of another type (JSON, a template) is
// data, and one a template engine fills in is not a script until it has. A
// file that is itself a view template (templates.go) is left to that.
func (p *embeddedParser) page(ctx context.Context, path string, src []byte, res *Result) error {
	if templates.Handles(path) || res.Status == StatusSkipped || res.Status == StatusFailed {
		return nil
	}
	inner, _ := p.registry.plainFor("javascript").(*genericParser)
	if inner == nil {
		return nil
	}
	blocks := scriptBlocks(src)
	defined := map[string]bool{}
	for _, b := range blocks {
		attrs, body := src[b[2]:b[3]], src[b[4]:b[5]]
		if len(bytes.TrimSpace(body)) == 0 || scriptSource.Match(attrs) || templateMark.Match(body) {
			continue
		}
		if m := scriptType.FindSubmatch(attrs); m != nil {
			switch strings.ToLower(string(m[1])) {
			case "", "module", "text/javascript", "application/javascript", "text/ecmascript", "application/ecmascript", "text/babel", "text/jsx":
			default:
				continue
			}
		}
		sub, err := inner.Parse(ctx, path, body)
		if err != nil {
			return err
		}
		if sub == nil {
			continue
		}
		shift := shiftTo(src, b[4])
		adoptBlockStatus(res, sub, shift)
		mergeShifted(res, sub, shift)
		for _, s := range sub.Symbols {
			if s.Kind == model.KindFunction {
				defined[s.Name] = true
			}
		}
	}
	if len(defined) == 0 {
		return nil
	}
	masked := markupOnly(src, blocks)
	for _, m := range inlineHandler.FindAllSubmatchIndex(masked, -1) {
		start, end := m[2], m[3]
		if start < 0 {
			start, end = m[4], m[5]
		}
		for _, c := range bareCall.FindAllSubmatchIndex(masked[start:end], -1) {
			name := string(masked[start+c[2] : start+c[3]])
			if !defined[name] {
				continue
			}
			at := start + c[2]
			line, col := bytes.Count(src[:at], []byte{'\n'})+1, at-lineStart(src, at)
			res.References = append(res.References, Reference{
				Name: name, Kind: "reference.call", ReceiverKind: model.ReceiverBare, ArgCount: model.ArityUnknown,
				Range: model.Range{Start: model.Position{Line: line, Col: col}, End: model.Position{Line: line, Col: col + len(name)}},
			})
		}
	}
	return nil
}

// razorBlock is one `@code { ... }` or `@functions { ... }` block: the offset
// of its opening brace and of its closing one.
type razorBlock struct{ open, close int }

// razorBlocks finds the C# member blocks of a Razor file.
func razorBlocks(src []byte) []razorBlock {
	var out []razorBlock
	for i := 0; i < len(src); i++ {
		if src[i] != '@' || (i > 0 && src[i-1] == '@') {
			continue
		}
		rest := src[i+1:]
		var kw int
		switch {
		case bytes.HasPrefix(rest, []byte("code")):
			kw = 4
		case bytes.HasPrefix(rest, []byte("functions")):
			kw = 9
		default:
			continue
		}
		j := i + 1 + kw
		for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
			j++
		}
		if j >= len(src) || src[j] != '{' {
			continue
		}
		if end := matchingBrace(src, j); end > 0 {
			out = append(out, razorBlock{open: j, close: end})
			i = end
		}
	}
	return out
}

// matchingBrace returns the offset of the `}` closing the `{` at open, reading
// past strings, character literals and comments; -1 when it never closes.
func matchingBrace(src []byte, open int) int {
	depth := 0
	for i := open; i < len(src); i++ {
		switch c := src[i]; {
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return i
			}
		case c == '"' || c == '\'':
			for i++; i < len(src) && src[i] != c && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return -1
			}
			i += end + 3
		}
	}
	return -1
}

// razorClassName is the C# type a Razor file compiles to: the file's name.
func razorClassName(path string) string {
	base := filepath.Base(path)
	if i := strings.IndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	var b strings.Builder
	for i := 0; i < len(base); i++ {
		c := base[i]
		if c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9') {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

// razor parses the members a Razor file declares in its `@code` and
// `@functions` blocks. The blocks are wrapped in a partial class named after
// the file (what the compiler makes of the file), everything else is blanked,
// and positions are mapped back: the wrapper takes the place of the text before
// the opening brace, so a line other than the brace's own is unchanged.
func (p *embeddedParser) razor(ctx context.Context, path string, src []byte, res *Result) error {
	blocks := razorBlocks(src)
	if len(blocks) == 0 {
		return nil
	}
	inner := p.registry.plainFor("c_sharp")
	if inner == nil {
		return nil
	}
	class := razorClassName(path)
	prefix := []byte("partial class " + class + "{")
	masked := blankedCopy(src)
	var syn []byte
	cursor := 0
	type fix struct{ delta int } // synthetic column minus file column
	fixes := map[int]fix{}
	for _, b := range blocks {
		copy(masked[b.open+1:b.close+1], src[b.open+1:b.close+1])
		ls := lineStart(src, b.open)
		syn = append(syn, masked[cursor:ls]...)
		syn = append(syn, prefix...)
		cursor = b.open + 1
		line := bytes.Count(src[:b.open], []byte{'\n'}) + 1
		fixes[line] = fix{delta: len(prefix) - (b.open + 1 - ls)}
	}
	syn = append(syn, masked[cursor:]...)

	sub, err := inner.Parse(ctx, path, syn)
	if err != nil {
		return err
	}
	if sub == nil {
		return nil
	}
	pos := func(q model.Position) model.Position {
		if f, ok := fixes[q.Line]; ok {
			q.Col -= f.delta
			if q.Col < 0 {
				q.Col = 0
			}
		}
		return q
	}
	rng := func(r model.Range) model.Range { return model.Range{Start: pos(r.Start), End: pos(r.End)} }
	classSeen := false
	for _, s := range sub.Symbols {
		if s.Name == class && s.Kind == model.KindClass {
			if classSeen {
				continue
			}
			classSeen = true
		}
		s.Range = rng(s.Range)
		res.Symbols = append(res.Symbols, s)
	}
	for _, r := range sub.References {
		r.Range = rng(r.Range)
		r.Value = pos(r.Value)
		res.References = append(res.References, r)
	}
	for _, i := range sub.Imports {
		i.Range = rng(i.Range)
		i.Scopes = mapScopes(i.Scopes, rng)
		res.Imports = append(res.Imports, i)
	}
	return nil
}
