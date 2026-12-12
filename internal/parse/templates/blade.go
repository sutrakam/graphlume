package templates

import (
	"regexp"
	"strings"
)

var (
	bladeComment = regexp.MustCompile(`(?s)\{\{--.*?--\}\}`)
	bladeEcho    = regexp.MustCompile(`(?s)\{\{(?:[^-]|-[^-])(.*?)\}\}|\{!!(.*?)!!\}`)
	bladeDir     = regexp.MustCompile(`@(?:if|elseif|unless|isset|empty|foreach|forelse|for|while|switch|case|include|includeIf|each|can|php|props)\s*\(`)
	bladeAttr    = regexp.MustCompile(`\s:[\w.\-]+="([^"]*)"`)
	bladeAs      = regexp.MustCompile(`\bas\s+\$(\w+)(?:\s*=>\s*\$(\w+))?`)
	bladeAssign  = regexp.MustCompile(`\$(\w+)\s*=[^=>]`)
)

var bladeKeywords = keywordSet(`if elseif else endif foreach as for while true false null
	and or not isset empty unset array list echo print count in_array implode explode
	json_encode e __ trans route url asset config old csrf_token auth session request
	optional now collect`)

var bladeBuiltinVars = keywordSet(`loop slot attributes errors component __env __data message`)

// Blade reads `{{ }}`, `{!! !!}`, the parenthesised argument of the control
// directives and `:attr="..."` component bindings. A `$name` the template did
// not bind itself (a `foreach ... as $x`, an assignment) is a value the
// controller passed with `view(..., compact(...))` or `->with(...)`: a KindVar
// use. A free function call is a helper. Method and property names after `->`
// belong to the value on the left and are not read.
//
// No owner is reported: nothing in a view's path proves which controller
// renders it. The controller names the view, `view('users.show')`, and that
// link is the controller's, not the template's.
func Blade(path string, src []byte) []Use {
	cfg := scanCfg{keywords: bladeKeywords, sigil: '$', memberOps: []string{"->", "?->", "::"}}
	src = bladeComment.ReplaceAllFunc(src, func(m []byte) []byte {
		out := make([]byte, len(m))
		for i, c := range m {
			if c == '\n' {
				out[i] = c
			} else {
				out[i] = ' '
			}
		}
		return out
	})
	type span struct {
		base int
		code string
	}
	var spans []span
	for _, m := range bladeEcho.FindAllSubmatchIndex(src, -1) {
		e := m[3]
		if e < 0 {
			e = m[5]
		}
		// Re-anchor on the byte after the opening braces so offsets stay exact.
		start := m[0] + 2
		if src[m[0]+1] == '!' {
			start = m[0] + 3
		}
		spans = append(spans, span{start, string(src[start:e])})
	}
	for _, m := range bladeDir.FindAllIndex(src, -1) {
		open := m[1] - 1
		if end := matchParen(src, open); end > 0 {
			spans = append(spans, span{open + 1, string(src[open+1 : end])})
		}
	}
	for _, m := range bladeAttr.FindAllSubmatchIndex(src, -1) {
		spans = append(spans, span{m[2], string(src[m[2]:m[3]])})
	}
	locals := map[string]bool{}
	for _, s := range spans {
		for _, a := range bladeAs.FindAllStringSubmatch(s.code, -1) {
			locals[a[1]], locals[a[2]] = true, true
		}
		for _, a := range bladeAssign.FindAllStringSubmatch(s.code, -1) {
			locals[a[1]] = true
		}
	}
	delete(locals, "")
	var out []Use
	seen := map[int]bool{}
	for _, s := range spans {
		for _, t := range cfg.tokens(s.code) {
			off := s.base + t.off
			if seen[off] || cfg.keywords[t.name] {
				continue
			}
			line, col := lineCol(src, off)
			switch {
			case t.sig:
				if locals[t.name] || bladeBuiltinVars[t.name] || strings.HasPrefix(t.name, "__") {
					continue
				}
				seen[off] = true
				out = append(out, Use{Name: t.name, Kind: KindVar, Line: line, Col: col})
			case t.call:
				seen[off] = true
				out = append(out, Use{Name: t.name, Kind: KindCall, Line: line, Col: col})
			}
		}
	}
	sortUses(out)
	return out
}
