package api

import (
	"regexp"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Mounts composed through a helper, one hop:
//
//	function mount(app, prefix, router) { app.use(prefix, router); }
//	mount(app, '/api/users', users);
//
// The helper's body passes two of its parameters to use(); each call site then
// supplies the parent, the literal prefix and the child. A helper that calls
// another helper is not followed.

var (
	jsHelperDef = relazy.New(`^(?:export\s+)?(?:async\s+)?(?:function\s+([a-zA-Z_$][\w$]*)\s*\(([^)]*)\)|(?:const|let|var)\s+([a-zA-Z_$][\w$]*)\s*=\s*(?:async\s*)?\(([^)]*)\)\s*=>)`)
	jsUseParams = relazy.New(`\b([a-zA-Z_$][\w$]*)\s*\.\s*use\s*\(\s*([a-zA-Z_$][\w$]*)\s*,\s*([a-zA-Z_$][\w$]*)\s*\)`)
)

type mountHelper struct {
	parent, prefix, child int // parameter positions
	line                  int // the definition's line, skipped at call sites
	use                   int // the line of its use(), no mount of its own
}

func readMountHelpers(lines []string) map[string]mountHelper {
	out := map[string]mountHelper{}
	for i, line := range lines {
		m := jsHelperDef.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		name, params := m[1], m[2]
		if name == "" {
			name, params = m[3], m[4]
		}
		pos := map[string]int{}
		for j, p := range strings.Split(params, ",") {
			pos[strings.TrimSpace(strings.SplitN(strings.TrimSpace(p), "=", 2)[0])] = j
		}
		for k := i; k < len(lines) && k < i+8; k++ {
			um := jsUseParams.FindStringSubmatch(lines[k])
			if um == nil {
				continue
			}
			pp, ok1 := pos[um[1]]
			pf, ok2 := pos[um[2]]
			pc, ok3 := pos[um[3]]
			if ok1 && ok2 && ok3 {
				out[name] = mountHelper{parent: pp, prefix: pf, child: pc, line: i, use: k}
			}
			break
		}
	}
	return out
}

// withoutHelperBodies drops the use() of each mount helper's body, whose
// prefix and router are its parameters: its call sites are the mounts.
func withoutHelperBodies(mounts []JSMount, lines []string) []JSMount {
	body := map[int]bool{}
	for _, h := range readMountHelpers(lines) {
		body[h.use+1] = true
	}
	kept := mounts[:0]
	for _, m := range mounts {
		if m.Expr == "" || !body[m.Line] {
			kept = append(kept, m)
		}
	}
	return kept
}

// helperMounts returns the mounts the helper's call sites make.
func helperMounts(lines []string, consts *constSet) []JSMount {
	helpers := readMountHelpers(lines)
	if len(helpers) == 0 {
		return nil
	}
	names := make([]string, 0, len(helpers))
	for n := range helpers {
		names = append(names, regexp.QuoteMeta(n))
	}
	call := regexp.MustCompile(`(?:^|[^\w$.])(` + strings.Join(names, "|") + `)\s*\(`)
	var out []JSMount
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "*") {
			continue
		}
		loc := call.FindStringSubmatchIndex(t)
		if loc == nil {
			continue
		}
		h := helpers[t[loc[2]:loc[3]]]
		if h.line == i {
			continue
		}
		args := splitTopLevelArgs(t[loc[1]:])
		if h.parent >= len(args) || h.prefix >= len(args) || h.child >= len(args) {
			continue
		}
		child := strings.TrimSpace(args[h.child])
		if !jsIdentPath.MatchString(child) {
			continue
		}
		m := JSMount{Parent: strings.TrimSpace(args[h.parent]), Child: child, Line: i + 1}
		p := consts.path(args[h.prefix])
		if m.Prefix = p.val; !p.full {
			m.Expr = args[h.prefix]
		}
		out = append(out, m)
	}
	return out
}
