package templates

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	razorModel  = regexp.MustCompile(`(?m)^\s*@model\s+([\w.<>]+)`)
	razorAccess = regexp.MustCompile(`\bModel\.([A-Za-z_]\w*)(\s*\()?`)
	razorBlock  = regexp.MustCompile(`@(?:foreach|if|for|while|switch|using|lock)\s*\(`)
)

// Razor reads `Model.X` in `@Model.X`, `@(...)` and the parenthesised head of
// `@if (...)` and `@foreach (...)`. Prose that merely contains the word Model
// is not inside any of those and is not read. The owner is the type the
// `@model` directive names, or, for a Razor Page under a `Pages` directory,
// the page model class the framework pairs with it (`Index.cshtml` is
// `IndexModel`). A view with neither has no proven model, so its uses carry no
// owner.
func Razor(path string, src []byte) []Use {
	owner := ""
	if m := razorModel.FindSubmatch(src); m != nil {
		t := string(m[1])
		if i := strings.IndexByte(t, '<'); i >= 0 {
			t = t[:i]
		}
		owner = t[strings.LastIndexByte(t, '.')+1:]
	} else if p := filepath.ToSlash(path); strings.Contains("/"+p, "/Pages/") && strings.HasSuffix(strings.ToLower(p), ".cshtml") {
		owner = stem(path) + "Model"
	}
	var out []Use
	add := func(base int, code string) {
		for _, m := range razorAccess.FindAllStringSubmatchIndex(code, -1) {
			if m[0] > 0 && (isIdentByte(code[m[0]-1]) || code[m[0]-1] == '.') {
				continue
			}
			kind := KindMember
			if m[4] >= 0 {
				kind = KindCall
			}
			line, col := lineCol(src, base+m[2])
			out = append(out, Use{Name: code[m[2]:m[3]], Kind: kind, Owner: owner, Typed: owner != "", Line: line, Col: col})
		}
	}
	for i := 0; i < len(src); i++ {
		if src[i] != '@' || (i+1 < len(src) && src[i+1] == '@') {
			continue
		}
		rest := src[i+1:]
		switch {
		case len(rest) > 0 && rest[0] == '(':
			if end := matchParen(src, i+1); end > 0 {
				add(i+1, string(src[i+1:end]))
				i = end
			}
		case razorBlockAt(src[i:]):
			open := i + strings.IndexByte(string(src[i:]), '(')
			if end := matchParen(src, open); end > 0 {
				add(open, string(src[open:end]))
				i = end
			}
		case strings.HasPrefix(string(rest), "Model."):
			j := 0
			for j < len(rest) && (isIdentByte(rest[j]) || rest[j] == '.') {
				j++
			}
			if j < len(rest) && rest[j] == '(' {
				j++
			}
			add(i+1, string(rest[:j]))
			i += j
		}
	}
	sortUses(out)
	return out
}

// matchParen returns the offset of the `)` closing the `(` at open, or -1.
func matchParen(src []byte, open int) int {
	depth := 0
	for i := open; i < len(src); i++ {
		switch src[i] {
		case '"':
			for i++; i < len(src) && src[i] != '"'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// razorBlockAt reports whether src opens with `@if (`, `@foreach (` and the
// like.
func razorBlockAt(src []byte) bool {
	loc := razorBlock.FindIndex(src[:min(len(src), 16)])
	return loc != nil && loc[0] == 0
}
