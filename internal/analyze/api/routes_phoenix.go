package api

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Phoenix (Elixir)
//
// A Phoenix router is a module of `scope ... do` blocks holding verb macros.
// Scopes nest paths and controller aliases; pipelines are not routes and their
// bodies are skipped.

var (
	phxScope    = relazy.New(`^scope\b\s*\(?\s*(.*)$`)
	phxAlias    = relazy.New(`^(?:alias:\s*)?([A-Z][\w.]*)`)
	phxAttr     = relazy.New(`^@(\w+)\s+"([^"]*)"\s*$`)
	phxInterp   = relazy.New(`#\{[^}]*\}`)
	phxDoTail   = relazy.New(`\)?\s*\bdo\s*$`)
	phxKeyword  = relazy.New(`^(\w+):\s+(.*)$`)
	phxVerb     = relazy.New(`^(get|post|put|patch|delete)\s*\(?\s*"([^"]*)"\s*,\s*([A-Z][\w.]*)\s*,\s*:(\w+)`)
	phxLive     = relazy.New(`^live\s*\(?\s*"([^"]*)"\s*,\s*([A-Z][\w.]*)`)
	phxResource = relazy.New(`^resources\s*\(?\s*"([^"]*)"\s*,\s*([A-Z][\w.]*)(.*)$`)
	phxOpt      = relazy.New(`\b(only|except):\s*(\[[^\]]*\]|:\w+)`)
	phxWord     = relazy.New(`\w+`)
	phxDo       = relazy.New(`\bdo\s*$`)
)

func isPhoenixRouterFile(p string) bool {
	return path.Base(p) == "router.ex"
}

type phxFrame struct {
	base, alias string
	skip        bool
}

var phxResourceActions = []struct{ action, method, suffix string }{
	{"index", "GET", ""}, {"edit", "GET", "/:id/edit"}, {"new", "GET", "/new"},
	{"show", "GET", "/:id"}, {"create", "POST", ""},
	{"update", "PATCH", "/:id"}, {"update", "PUT", "/:id"}, {"delete", "DELETE", "/:id"},
}

func phxModule(alias, ctrl string) string {
	if alias == "" {
		return ctrl
	}
	return alias + "." + ctrl
}

// phxScopeArgs reads a scope's path and alias, given in place or by keyword.
// A path that is neither a string nor a module attribute holding one is
// UnreadPart.
func phxScopeArgs(rest string, attrs map[string]string) (p, alias string) {
	value := func(expr string) string {
		expr = strings.TrimSpace(expr)
		if name, ok := strings.CutPrefix(expr, "@"); ok {
			if v, ok := attrs[name]; ok {
				return v
			}
		}
		if len(expr) > 1 && expr[0] == '"' && strings.IndexByte(expr[1:], '"') == len(expr)-2 {
			return phxInterp.ReplaceAllString(expr[1:len(expr)-1], UnreadPart)
		}
		return UnreadPart
	}
	for i, a := range splitTopLevelArgs(phxDoTail.ReplaceAllString(rest, "") + ")") {
		if kw := phxKeyword.FindStringSubmatch(a); kw != nil {
			switch kw[1] {
			case "path":
				p = value(kw[2])
			case "alias":
				if m := phxAlias.FindStringSubmatch(kw[2]); m != nil {
					alias = m[1]
				}
			}
			continue
		}
		if m := phxAlias.FindStringSubmatch(a); m != nil {
			alias = m[1]
		} else if i == 0 {
			p = value(a)
		}
	}
	return p, alias
}

func extractPhoenix(lines []string) []Route {
	var out []Route
	stack := []phxFrame{{}}
	attrs := map[string]string{} // the module's string attributes: @base "/api"
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line == "end" {
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if m := phxAttr.FindStringSubmatch(line); m != nil {
			attrs[m[1]] = m[2]
			continue
		}
		cur := stack[len(stack)-1]
		opens := phxDo.MatchString(line)
		emit := func(method, p, recv, action string) {
			out = append(out, Route{
				Method: method, Path: p, Handler: action, HandlerRecv: recv,
				Framework: FrameworkPhoenix, Line: i + 1, Confidence: model.ConfidenceHigh,
			})
		}
		next := cur
		switch {
		case strings.HasPrefix(line, "pipeline "):
			next.skip = true
		case strings.HasPrefix(line, "scope"):
			if m := phxScope.FindStringSubmatch(line); m != nil {
				p, alias := phxScopeArgs(m[1], attrs)
				if p != "" {
					next.base = webJoin(cur.base, p)
				}
				if alias != "" {
					next.alias = phxModule(cur.alias, alias)
				}
			}
		case cur.skip:
		default:
			if m := phxVerb.FindStringSubmatch(line); m != nil {
				emit(strings.ToUpper(m[1]), webJoin(cur.base, m[2]), phxModule(cur.alias, m[3]), m[4])
			} else if m := phxLive.FindStringSubmatch(line); m != nil {
				emit("GET", webJoin(cur.base, m[1]), phxModule(cur.alias, m[2]), "")
			} else if m := phxResource.FindStringSubmatch(line); m != nil {
				base := webJoin(cur.base, m[1])
				recv := phxModule(cur.alias, m[2])
				var only, except map[string]bool
				for _, o := range phxOpt.FindAllStringSubmatch(m[3], -1) {
					set := map[string]bool{}
					for _, w := range phxWord.FindAllString(o[2], -1) {
						set[w] = true
					}
					if o[1] == "only" {
						only = set
					} else {
						except = set
					}
				}
				for _, a := range phxResourceActions {
					if only != nil && !only[a.action] || except != nil && except[a.action] {
						continue
					}
					emit(a.method, base+a.suffix, recv, a.action)
				}
				seg := path.Base(m[1])
				next.base = base + "/:" + railsSingular(seg) + "_id"
			}
		}
		if opens {
			stack = append(stack, next)
		}
	}
	return out
}
