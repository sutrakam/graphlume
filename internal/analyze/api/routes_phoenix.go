package api

import (
	"path"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Phoenix (Elixir)
//
// A Phoenix router is a module of `scope ... do` blocks holding verb macros.
// Scopes nest paths and controller aliases; pipelines are not routes and their
// bodies are skipped.

var (
	phxScope    = relazy.New(`^scope\b\s*\(?\s*(?:"([^"]*)")?\s*,?\s*([A-Z][\w.]*)?`)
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

func extractPhoenix(lines []string) []Route {
	var out []Route
	stack := []phxFrame{{}}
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
				if m[1] != "" {
					next.base = webJoin(cur.base, m[1])
				}
				if m[2] != "" {
					next.alias = phxModule(cur.alias, m[2])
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
