package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// The entries of a Django urlconf, read as calls: several on one line, in a
// list of their own that an include() names, in the list written inside an
// include(), or added to urlpatterns afterwards.

// djangoEntry is one path() that names a view.
type djangoEntry struct {
	line int
	path readPath
	view string
	list string // DjangoURLPatterns, or a list nothing in the file serves
}

var (
	djangoListName = relazy.New(`(?m)(\w+)\s*(?::[^=\n]+)?\+?=\s*(?:(i18n_patterns)\s*)?$`)
	djangoAdded    = relazy.New(`(\w+)\s*\.\s*(?:append|extend|insert)\s*$`)
	djangoJoined   = relazy.New(`(?m)^\s*urlpatterns\s*(?:\+=|=[^=\n]*\+|\.extend\()\s*(\w+)\s*\)?\s*$`)
	djangoView     = relazy.New(`^((?:\w+(?:\([^()]*\))?\s*\(\s*)*[\w.]+)`)
	djangoModule   = relazy.New(`^\(?\s*["']([\w.]+)["']`)
	djangoListRef  = relazy.New(`^\(?\s*(\w+)\s*(?:,|$)`)
)

// djangoScan reads a urlconf's entries and its include()s of other modules.
// ok is false for a file with no urlpatterns.
func djangoScan(code []string) (entries []djangoEntry, mounts []PyMount, ok bool) {
	src := strings.Join(code, "\n")
	if !strings.Contains(src, DjangoURLPatterns) {
		return nil, nil, false
	}
	names := pyStringConsts(code)
	v := newCodeView(src, scanJava)
	v.code = maskPython(src)
	calls := v.allCalls()

	// outer is the bracket each offset's outermost expression starts with.
	outer := make([]int, len(calls))
	{
		depth, start, k := 0, -1, 0
		for i := 0; i < len(v.code) && k < len(calls); i++ {
			for k < len(calls) && calls[k].NameStart == i {
				outer[k] = start
				k++
			}
			switch v.code[i] {
			case '(', '[', '{':
				if _, paired := v.pair[i]; paired {
					if depth == 0 {
						start = i
					}
					depth++
				}
			case ')', ']', '}':
				if _, paired := v.pair[i]; paired {
					if depth--; depth == 0 {
						start = -1
					}
				}
			}
		}
	}
	type found struct {
		entry   djangoEntry
		prefix  readPath
		include string // what include() is given
	}
	var all []found
	prefixAt := map[int]readPath{} // a path() call's own path below those around it
	served := map[string][]readPath{}
	for i, c := range calls {
		if c.Name != "path" && c.Name != "re_path" && c.Name != "url" || c.RecvStart != c.NameStart || len(c.Args) < 2 {
			continue
		}
		expr, view := v.arg(c.Args[0]), strings.TrimSpace(v.arg(c.Args[1]))
		for _, a := range c.Args {
			switch k, val, named := pyKeywordArg(v.arg(a)); {
			case named && k == "route":
				expr = val
			case named && k == "view":
				view = val
			}
		}
		p := pyReadPath(expr, names)
		if !p.full && outer[i] < 0 {
			continue // some other function called path
		}
		p.val = djangoRoutePath(p.val, c.Name != "path")

		list, prefix := "", readPath{full: true}
		if outer[i] >= 0 {
			before := v.code[max(0, outer[i]-200):outer[i]]
			if m := djangoListName.FindStringSubmatch(before); m != nil {
				list = m[1]
				if m[2] != "" {
					// The language is part of the URL, and which are served
					// without one is a setting.
					prefix = readPath{val: "/" + UnreadPart}
				}
			} else if m := djangoAdded.FindStringSubmatch(before); m != nil {
				list = m[1]
			}
		}
		// Written inside the include() of another entry.
		for up := c.Parent; up >= 0; up = calls[up].Parent {
			if outerPrefix, ok := prefixAt[up]; ok {
				prefix = outerPrefix
				break
			}
		}
		whole := djangoJoin(prefix, p)
		prefixAt[i] = whole
		f := found{entry: djangoEntry{line: v.line(c.NameStart), path: p, view: view, list: list}, prefix: prefix}
		if rest, isInclude := strings.CutPrefix(view, "include"); isInclude && strings.HasPrefix(strings.TrimSpace(rest), "(") {
			f.include = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), "("))
			if m := djangoListRef.FindStringSubmatch(strings.TrimSuffix(f.include, ")")); m != nil {
				served[m[1]] = append(served[m[1]], whole)
			}
		}
		all = append(all, f)
	}
	for _, m := range djangoJoined.FindAllStringSubmatch(v.code, -1) {
		served[m[1]] = append(served[m[1]], readPath{full: true})
	}
	for _, f := range all {
		at := []readPath{{full: true}}
		list := DjangoURLPatterns
		if f.entry.list != DjangoURLPatterns {
			if got := served[f.entry.list]; len(got) > 0 {
				at = got
			} else {
				list = f.entry.list
			}
		}
		for _, base := range at {
			whole := djangoJoin(djangoJoin(base, f.prefix), f.entry.path)
			if f.include == "" {
				e := f.entry
				e.path, e.list = whole, list
				if !strings.HasSuffix(e.view, ".urls") {
					entries = append(entries, e)
				}
				continue
			}
			if m := djangoModule.FindStringSubmatch(f.include); m != nil && list == DjangoURLPatterns {
				mounts = append(mounts, PyMount{Parent: DjangoURLPatterns, Module: m[1], Prefix: whole.val, Line: f.entry.line})
			}
		}
	}
	return entries, mounts, true
}

// djangoJoin puts one part of a URL after another, as Django does: nothing
// comes between them.
func djangoJoin(a, b readPath) readPath {
	out := readPath{val: a.val + b.val, full: a.full && b.full}
	if a.val == "/"+UnreadPart {
		out.val = joinRoutePath(a.val, b.val)
	}
	return out
}

func djangoRoutes(entries []djangoEntry) []Route {
	var out []Route
	for _, e := range entries {
		m := djangoView.FindStringSubmatch(e.view)
		if m == nil {
			continue
		}
		// The innermost dotted name is the view; see extractDjango.
		inner := m[1]
		if im := djangoInner.FindStringSubmatch(inner); im != nil {
			inner = im[1]
		}
		out = append(out, Route{
			Path:       "/" + strings.TrimPrefix(e.path.val, "/"),
			Handler:    lastIdent(strings.TrimSuffix(inner, ".as_view")),
			Framework:  FrameworkDjango,
			Line:       e.line,
			Confidence: model.ConfidenceMedium,
			Unresolved: unreadNote(readPath{full: true}, e.path, readPath{full: true}),
		})
	}
	return out
}
