package api

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Ruby on Rails
//
// config/routes.rb is a DSL of nested `do ... end` blocks, so the scan keeps a
// stack of the blocks it is inside. Each frame knows the path its children
// hang from, which is how `resources :users do resources :posts end` becomes
// /users/:user_id/posts. Only the DSL's own spellings are read: a file other
// than config/routes.rb (or config/routes/*.rb) is never scanned.

var (
	railsVerbCall = relazy.New(`^(get|post|put|patch|delete)\b\s*\(?\s*(.*)$`)
	railsRootCall = relazy.New(`^root\b\s*\(?\s*(.*)$`)
	railsResource = relazy.New(`^(resources|resource)\b\s*\(?\s*(.*)$`)
	railsScopeCmd = relazy.New(`^(namespace|scope)\b\s*\(?\s*(.*)$`)
	railsBlockDo  = relazy.New(`\bdo(?:\s*\|[^|]*\|)?\s*$`)
	railsOpener   = relazy.New(`^(?:if|unless|case|begin|while|until|for)\b`)
	railsTo       = relazy.New(`(?:\bto:\s*|=>\s*)['"]([\w/:]+)#(\w+)['"]`)
	railsOn       = relazy.New(`\bon:\s*:(member|collection)\b`)
	railsOpt      = relazy.New(`\b(only|except):\s*(%i\[[^\]]*\]|\[[^\]]*\]|:\w+)`)
	railsOptStr   = relazy.New(`\b(path|module|controller|param):\s*['":]\s*(\w[\w/]*)`)
	railsNames    = relazy.New(`:(\w+)|['"]([\w/]+)['"]`)
	railsNameList = relazy.New(`^\(?\s*((?::\w+|['"][\w/]+['"])(?:\s*,\s*(?::\w+|['"][\w/]+['"]))*)`)
	railsFirstStr = relazy.New(`^\s*['"]([^'"]*)['"]`)
	railsWord     = relazy.New(`\w+`)
)

func isRailsRoutesFile(p string) bool {
	if !strings.HasSuffix(p, ".rb") {
		return false
	}
	return p == "config/routes.rb" || strings.HasSuffix(p, "/config/routes.rb") ||
		strings.Contains(p, "config/routes/")
}

type railsFrame struct {
	// skip marks a block whose routes are not emitted (concern bodies are
	// templates mixed into resources elsewhere).
	skip bool
	// base is the path children hang from; module the controller namespace.
	base, module string
	// ctrl is the controller of the resources block, for `get :action`.
	ctrl string
	// member and collection are the bases for those sub-blocks.
	member, collection string
	// kind is "member" or "collection" for those sub-blocks.
	kind string
}

var railsResourceActions = []struct{ action, method, suffix string }{
	{"index", "GET", ""}, {"create", "POST", ""}, {"new", "GET", "/new"},
	{"edit", "GET", "/:id/edit"}, {"show", "GET", "/:id"},
	{"update", "PATCH", "/:id"}, {"update", "PUT", "/:id"}, {"destroy", "DELETE", "/:id"},
}

func railsCamel(s string) string {
	parts := strings.Split(s, "/")
	for i, p := range parts {
		segs := strings.Split(p, "_")
		for j, sg := range segs {
			if sg != "" {
				segs[j] = strings.ToUpper(sg[:1]) + sg[1:]
			}
		}
		parts[i] = strings.Join(segs, "")
	}
	// The Ruby parser names a nested constant with dots (`Api.TagsController`),
	// whether it is written `module Api; class TagsController` or
	// `class Api::TagsController`, and a handler is bound by that name.
	return strings.Join(parts, ".")
}

func railsSingular(s string) string {
	switch {
	case strings.HasSuffix(s, "ies") && len(s) > 3:
		return s[:len(s)-3] + "y"
	case strings.HasSuffix(s, "ses") && len(s) > 3:
		return s[:len(s)-2]
	case strings.HasSuffix(s, "s") && len(s) > 1:
		return s[:len(s)-1]
	}
	return s
}

// railsController names the controller class for a `users` or `admin/users`
// controller path under the frame's module.
func railsController(module, ctrl string) string {
	if ctrl == "" {
		return ""
	}
	return railsCamel(strings.Trim(module+ctrl, "/")) + "Controller"
}

func railsList(rest, key string) (set map[string]bool, ok bool) {
	for _, m := range railsOpt.FindAllStringSubmatch(rest, -1) {
		if m[1] != key {
			continue
		}
		set = map[string]bool{}
		for _, w := range railsWord.FindAllString(strings.TrimPrefix(m[2], "%i"), -1) {
			set[w] = true
		}
		return set, true
	}
	return nil, false
}

// extractRailsLines is the line scan extractRails falls back to when the file
// has no syntax tree.
func extractRailsLines(lines []string) []Route {
	var out []Route
	var stack []railsFrame
	top := func() railsFrame {
		if len(stack) == 0 {
			return railsFrame{}
		}
		return stack[len(stack)-1]
	}
	emit := func(method, p, ctrl, action string, line int) {
		out = append(out, Route{
			Method: method, Path: p, Handler: action, HandlerRecv: ctrl,
			Framework: FrameworkRails, Line: line, Confidence: model.ConfidenceHigh,
		})
	}

	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cur := top()
		opens := railsBlockDo.MatchString(line)
		if line == "end" || strings.HasPrefix(line, "end ") || strings.HasPrefix(line, "end.") {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		push := func(f railsFrame) {
			if opens {
				if cur.skip {
					f.skip = true
				}
				stack = append(stack, f)
			}
		}
		inherit := railsFrame{base: cur.base, module: cur.module, ctrl: cur.ctrl,
			member: cur.member, collection: cur.collection, skip: cur.skip}

		switch {
		case railsOpener.MatchString(line):
			stack = append(stack, inherit)
			continue
		case strings.HasPrefix(line, "member") && opens:
			f := inherit
			f.base, f.kind = cur.member, "member"
			stack = append(stack, f)
			continue
		case strings.HasPrefix(line, "collection") && opens:
			f := inherit
			f.base, f.kind = cur.collection, "collection"
			stack = append(stack, f)
			continue
		case strings.HasPrefix(line, "concern ") || strings.HasPrefix(line, "concern("):
			f := inherit
			f.skip = true
			push(f)
			continue
		}

		if m := railsScopeCmd.FindStringSubmatch(line); m != nil {
			f := inherit
			rest := m[2]
			seg := ""
			if fm := railsFirstStr.FindStringSubmatch(rest); fm != nil {
				seg = fm[1]
			} else if nm := railsNames.FindStringSubmatch(rest); nm != nil && strings.HasPrefix(strings.TrimSpace(rest), ":") && m[1] == "namespace" {
				seg = nm[1]
			}
			if m[1] == "namespace" {
				name := seg
				for _, o := range railsOptStr.FindAllStringSubmatch(rest, -1) {
					if o[1] == "path" {
						name = o[2]
					}
				}
				f.base = webJoin(cur.base, name)
				f.module = cur.module + seg + "/"
			} else {
				if seg != "" {
					f.base = webJoin(cur.base, seg)
				}
				for _, o := range railsOptStr.FindAllStringSubmatch(rest, -1) {
					switch o[1] {
					case "path":
						f.base = webJoin(f.base, o[2])
					case "module":
						f.module = cur.module + o[2] + "/"
					}
				}
			}
			f.member, f.collection = f.base, f.base
			push(f)
			continue
		}

		if m := railsResource.FindStringSubmatch(line); m != nil {
			plural := m[1] == "resources"
			rest := m[2]
			only, hasOnly := railsList(rest, "only")
			except, hasExcept := railsList(rest, "except")
			pathOpt, ctrlOpt := "", ""
			for _, o := range railsOptStr.FindAllStringSubmatch(rest, -1) {
				switch o[1] {
				case "path":
					pathOpt = o[2]
				case "controller":
					ctrlOpt = o[2]
				}
			}
			var names []string
			if hm := railsNameList.FindStringSubmatch(rest); hm != nil {
				for _, nm := range railsNames.FindAllStringSubmatch(hm[1], -1) {
					names = append(names, nm[1]+nm[2])
				}
			}
			var last railsFrame
			for _, name := range names {
				seg := name
				if pathOpt != "" {
					seg = pathOpt
				}
				ctrl := name
				if ctrlOpt != "" {
					ctrl = ctrlOpt
				}
				base := webJoin(cur.base, seg)
				f := inherit
				f.ctrl = railsController(cur.module, ctrl)
				if plural {
					f.member = base + "/:id"
					f.collection = base
					f.base = base + "/:" + railsSingular(name) + "_id"
				} else {
					f.member, f.collection, f.base = base, base, base
				}
				last = f
				if cur.skip {
					continue
				}
				for _, a := range railsResourceActions {
					if !plural && a.action == "index" {
						continue
					}
					if hasOnly && !only[a.action] || hasExcept && except[a.action] {
						continue
					}
					p := base + a.suffix
					if !plural {
						p = base + strings.TrimPrefix(a.suffix, "/:id")
					}
					emit(a.method, p, f.ctrl, a.action, i+1)
				}
			}
			if len(names) > 0 {
				push(last)
			} else {
				push(inherit)
			}
			continue
		}

		if m := railsRootCall.FindStringSubmatch(line); m != nil {
			if tm := railsTo.FindStringSubmatch(m[1]); tm != nil && !cur.skip {
				emit("GET", webJoin(cur.base, "/"), railsController(cur.module, tm[1]), tm[2], i+1)
			} else if fm := railsFirstStr.FindStringSubmatch(m[1]); fm != nil && strings.Contains(fm[1], "#") && !cur.skip {
				ca := strings.SplitN(fm[1], "#", 2)
				emit("GET", webJoin(cur.base, "/"), railsController(cur.module, ca[0]), ca[1], i+1)
			}
			continue
		}

		if m := railsVerbCall.FindStringSubmatch(line); m != nil {
			if cur.skip {
				push(inherit)
				continue
			}
			method := strings.ToUpper(m[1])
			rest := m[2]
			base := cur.base
			if cur.kind == "" {
				if om := railsOn.FindStringSubmatch(rest); om != nil {
					if om[1] == "member" {
						base = cur.member
					} else {
						base = cur.collection
					}
				}
			}
			ctrl, action, seg := cur.ctrl, "", ""
			trimmed := strings.TrimSpace(rest)
			switch {
			case strings.HasPrefix(trimmed, ":"):
				if nm := railsWord.FindString(trimmed[1:]); nm != "" {
					seg, action = nm, nm
				}
			default:
				if fm := railsFirstStr.FindStringSubmatch(trimmed); fm != nil {
					seg = fm[1]
				}
			}
			if tm := railsTo.FindStringSubmatch(rest); tm != nil {
				ctrl, action = railsController(cur.module, tm[1]), tm[2]
			} else if action == "" {
				ctrl = ""
			}
			if seg != "" {
				emit(method, webJoin(base, path.Clean("/"+seg)), ctrl, action, i+1)
			}
			push(inherit)
			continue
		}

		// Any other block opener (constraints, defaults, draw) keeps the
		// enclosing frame in force.
		push(inherit)
	}
	return out
}

// webJoin is joinRoutePath that never returns an empty path: a root route under
// a "/" scope is "/", not "".
func webJoin(prefix, sub string) string {
	if r := joinRoutePath(prefix, sub); r != "" {
		return r
	}
	return "/"
}
