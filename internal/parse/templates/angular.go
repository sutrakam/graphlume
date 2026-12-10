package templates

import (
	"regexp"
	"strings"
)

var (
	ngInterp  = regexp.MustCompile(`(?s)\{\{(.*?)\}\}`)
	ngAttr    = regexp.MustCompile(`(?s)\s(?:\(|\[|\*)[^\s=<>"']*=\s*"([^"]*)"`)
	ngControl = regexp.MustCompile(`@(?:if|else\s+if|switch|case)\s*\(([^)]*)\)`)
	ngFor     = regexp.MustCompile(`@for\s*\(\s*\w+\s+of\s+([^;)]*)`)
	ngLet     = regexp.MustCompile(`\blet\s+(\w+)|\bas\s+(\w+)`)
	ngForVar  = regexp.MustCompile(`@for\s*\(\s*(\w+)\s+of\b`)
	ngElse    = regexp.MustCompile(`;\s*else\s+\w+`)
)

var ngKeywords = keywordSet(`true false null undefined this let of as track index
	typeof void in new $event $any else then`)

// Angular reads `*.component.html`: interpolations, property, event and
// structural bindings, and control-flow blocks. Every free name is a member of
// the component class the file name proves (`user-card.component.html` is
// `UserCardComponent`), which is the Angular style guide's naming and what
// `ng generate` writes.
func Angular(path string, src []byte) []Use {
	owner := camel(stem(path)) + "Component"
	cfg := scanCfg{keywords: ngKeywords, memberOps: []string{".", "?."}, keyColon: true}
	// A name a structural directive binds is in scope on the whole element, and
	// the element's other bindings read it; reading locals file-wide drops a
	// member that a local of the same name shadows somewhere, which is the
	// side to err on.
	locals := map[string]bool{}
	for _, re := range []*regexp.Regexp{ngAttr, ngControl} {
		for _, m := range re.FindAllSubmatch(src, -1) {
			for _, l := range ngLet.FindAllStringSubmatch(string(m[1]), -1) {
				locals[l[1]+l[2]] = true
			}
		}
	}
	for _, m := range ngForVar.FindAllSubmatch(src, -1) {
		locals[string(m[1])] = true
	}
	var out []Use
	add := func(m []int) {
		expr := string(src[m[2]:m[3]])
		base := m[2]
		// `; else tpl` names a template reference variable, not a member.
		expr = ngElse.ReplaceAllStringFunc(expr, func(s string) string { return strings.Repeat(" ", len(s)) })
		// A pipe and its arguments are not part of the first expression.
		if i := pipeAt(expr); i >= 0 {
			expr = expr[:i]
		}
		for _, t := range cfg.tokens(expr) {
			if cfg.keywords[t.name] || locals[t.name] {
				continue
			}
			kind := KindMember
			if t.call {
				kind = KindCall
			}
			line, col := lineCol(src, base+t.off)
			out = append(out, Use{Name: t.name, Kind: kind, Owner: owner, Typed: true, Line: line, Col: col})
		}
	}
	for _, re := range []*regexp.Regexp{ngInterp, ngAttr, ngControl, ngFor} {
		for _, m := range re.FindAllSubmatchIndex(src, -1) {
			add(m)
		}
	}
	sortUses(out)
	return out
}

// pipeAt is the offset of the first `|` that is a pipe, not `||`, or -1.
func pipeAt(expr string) int {
	for i := 0; i < len(expr); i++ {
		if expr[i] != '|' {
			continue
		}
		if i+1 < len(expr) && expr[i+1] == '|' {
			i++
			continue
		}
		return i
	}
	return -1
}
