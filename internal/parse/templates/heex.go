package templates

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	heexTag   = regexp.MustCompile(`(?s)<%[=]?(.*?)%>`)
	heexComp  = regexp.MustCompile(`<\.([a-z_]\w*)`)
	heexFn    = regexp.MustCompile(`\bfn\s+([^>]*?)->`)
	heexGen   = regexp.MustCompile(`\b([a-z_]\w*)\s*<-`)
	heexBlock = regexp.MustCompile(`\bdo\s+([a-z_]\w*)?\s*->`)
)

var heexKeywords = keywordSet(`if unless else end do for in fn case cond when and or not
	nil true false with raise try rescue catch after import alias use require`)

// HEEx reads the Elixir in `<%= %>`, in `={ }` attributes and in `{@name}`
// body interpolations, plus the `<.name>` function components. An `@name` is an
// assign the view or LiveView set; a call is a function the template's module
// or its imports define. Owner is the module the file name proves:
// `page_html/home.html.heex` is `PageHTML`, `counter_live.html.heex` is
// `CounterLive`.
func HEEx(path string, src []byte) []Use {
	owner := phoenixModule(path)
	cfg := scanCfg{keywords: heexKeywords, sigil: '@', memberOps: []string{"."}, keyColon: true}
	var out []Use
	emit := func(base int, code string, locals map[string]bool) {
		for _, t := range cfg.tokens(code) {
			if cfg.keywords[t.name] || (!t.sig && locals[t.name]) {
				continue
			}
			line, col := lineCol(src, base+t.off)
			switch {
			case t.sig:
				out = append(out, Use{Name: t.name, Kind: KindVar, Owner: owner, Line: line, Col: col})
			case t.call:
				out = append(out, Use{Name: t.name, Kind: KindCall, Owner: owner, Line: line, Col: col})
			}
		}
	}
	spans := [][2]int{}
	for _, m := range heexTag.FindAllSubmatchIndex(src, -1) {
		if c := string(src[m[2]:m[3]]); strings.HasPrefix(c, "#") || strings.HasPrefix(c, "%") {
			continue
		}
		spans = append(spans, [2]int{m[2], m[3]})
	}
	for i := 0; i+1 < len(src); i++ {
		if src[i] != '{' || (src[i-boolToInt(i > 0)] != '=' && src[i+1] != '@') || (i > 0 && src[i-1] == '%') {
			continue
		}
		if end := matchBrace(src, i); end > 0 {
			spans = append(spans, [2]int{i + 1, end})
			i = end
		}
	}
	for _, s := range spans {
		code := string(src[s[0]:s[1]])
		locals := map[string]bool{}
		for _, f := range heexFn.FindAllStringSubmatch(code, -1) {
			for _, n := range strings.FieldsFunc(f[1], func(r rune) bool { return r == ',' || r == ' ' || r == '(' || r == ')' }) {
				locals[n] = true
			}
		}
		for _, g := range heexGen.FindAllStringSubmatch(code, -1) {
			locals[g[1]] = true
		}
		for _, b := range heexBlock.FindAllStringSubmatch(code, -1) {
			locals[b[1]] = true
		}
		emit(s[0], code, locals)
	}
	for _, m := range heexComp.FindAllSubmatchIndex(src, -1) {
		line, col := lineCol(src, m[2])
		out = append(out, Use{Name: string(src[m[2]:m[3]]), Kind: KindCall, Owner: owner, Line: line, Col: col})
	}
	sortUses(out)
	return out
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// matchBrace returns the offset of the `}` closing the `{` at open, or -1.
func matchBrace(src []byte, open int) int {
	depth := 0
	for i := open; i < len(src); i++ {
		switch src[i] {
		case '"':
			for i++; i < len(src) && src[i] != '"'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		case '\n':
			if depth > 0 && i-open > 4000 {
				return -1
			}
		}
	}
	return -1
}

// phoenixModule is the view or LiveView module a template belongs to.
func phoenixModule(path string) string {
	dir := filepath.Base(filepath.Dir(path))
	switch {
	case strings.HasSuffix(dir, "_html"):
		return camel(strings.TrimSuffix(dir, "_html")) + "HTML"
	case strings.HasSuffix(dir, "_view"), strings.HasSuffix(dir, "_live"):
		return camel(dir)
	}
	s := stem(path)
	if strings.HasSuffix(s, "_live") || strings.HasSuffix(s, "_view") {
		return camel(s)
	}
	return ""
}
