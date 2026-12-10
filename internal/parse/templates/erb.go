package templates

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	erbTag    = regexp.MustCompile(`(?s)<%[-=]?(.*?)-?%>`)
	erbParams = regexp.MustCompile(`\|([^|]*)\|`)
	erbAssign = regexp.MustCompile(`\b([a-z_]\w*)\s*(?:,\s*[a-z_]\w*\s*)*=[^=~>]`)
)

var erbKeywords = keywordSet(`if unless else elsif end do while until for in case when
	then and or not nil true false self yield begin rescue ensure return def class
	module next break redo retry super defined? lambda proc`)

// ERB reads the Ruby inside `<% %>` and `<%= %>`. A free lower-case name that
// the template did not itself bind (a block parameter, an assignment) is a
// method the view calls: a helper, or a controller method exposed with
// `helper_method`. Owner is the controller whose action renders the view, taken
// from Rails' own layout, `app/views/<controller>/<action>.html.erb`.
func ERB(path string, src []byte) []Use {
	owner := railsController(path)
	cfg := scanCfg{keywords: erbKeywords, sigil: '@', memberOps: []string{".", "::"}, keyColon: true}
	locals := map[string]bool{}
	var out []Use
	for _, m := range erbTag.FindAllSubmatchIndex(src, -1) {
		code := string(src[m[2]:m[3]])
		if strings.HasPrefix(code, "#") || strings.HasPrefix(code, "%") {
			continue
		}
		for _, p := range erbParams.FindAllStringSubmatch(code, -1) {
			for _, n := range strings.FieldsFunc(p[1], func(r rune) bool { return r == ',' || r == ' ' || r == '(' || r == ')' }) {
				locals[n] = true
			}
		}
		for _, a := range erbAssign.FindAllStringSubmatch(code, -1) {
			locals[a[1]] = true
		}
		for _, t := range cfg.tokens(code) {
			if cfg.keywords[t.name] || (!t.sig && locals[t.name]) {
				continue
			}
			line, col := lineCol(src, m[2]+t.off)
			switch {
			case t.sig:
				out = append(out, Use{Name: t.name, Kind: KindVar, Owner: owner, Line: line, Col: col})
			case t.name[0] >= 'A' && t.name[0] <= 'Z':
				// A constant is a class or module, not a method the view calls.
			default:
				out = append(out, Use{Name: t.name, Kind: KindCall, Owner: owner, Line: line, Col: col})
			}
		}
	}
	sortUses(out)
	return out
}

// railsController is the controller class a view under app/views belongs to,
// or "" when the path is not in that layout.
func railsController(path string) string {
	dir := filepath.ToSlash(filepath.Dir(path))
	parts := strings.Split(dir, "/")
	for i, p := range parts {
		if p == "views" && i+1 < len(parts) {
			rest := parts[i+1:]
			if rest[0] == "layouts" || rest[0] == "shared" {
				return ""
			}
			return camel(rest[len(rest)-1]) + "Controller"
		}
	}
	return ""
}
