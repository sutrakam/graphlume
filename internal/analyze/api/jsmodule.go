package api

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// What a JS/TS module passes on to others: re-exports, routers made for
// another file to mount, and the directories @fastify/autoload registers.

// JSAutoload is one `register(autoload, { dir, options: { prefix } })`: every
// plugin under the directory is served below the prefix and the names of the
// directories it is in.
type JSAutoload struct {
	// Parent is the instance the plugins are registered on.
	Parent string
	// Dir is relative to the file, "" for its own directory.
	Dir    string
	Prefix string
	// NoDirPrefix is dirNameRoutePrefix: false.
	NoDirPrefix bool
	// RouteParams is routeParams: true: a directory named _id is /:id.
	RouteParams bool
}

var (
	jsReExport      = relazy.New(`^export\s*\{([^}]*)\}\s*from\s*['"]([^'"]+)['"]`)
	jsReExportAll   = relazy.New(`^export\s*\*\s*from\s*['"]([^'"]+)['"]`)
	jsExportRequire = relazy.New(`(?:^|[{,\s])(?:(?:module\.)?exports\.)?([A-Za-z_$][\w$]*)\s*[:=]\s*require\(\s*['"]([^'"]+)['"]\s*\)`)
	jsRouterMade    = relazy.New(`^(?:new\s+)?(?:(?:express|require\(\s*['"]express['"]\s*\))\s*\.\s*Router|Router|KoaRouter)\s*(?:<[^>]*>)?\s*\(`)
	jsThisRouter    = relazy.New(`\bthis\s*\.\s*([A-Za-z_$][\w$]*)\s*\.\s*(?:get|post|put|patch|delete|all|route|use)\s*\(`)
	jsExportsClass  = relazy.New(`(?m)^\s*(?:export\s+(?:default\s+)?(?:abstract\s+)?class\b|module\.exports\s*=\s*(?:new\s+)?[A-Z]\w*)|^\s*export\s*(?:default\s+[A-Z]\w*|\{)`)
	jsWrappedPlugin = relazy.New(`(?m)^\s*(?:export\s+default|module\.exports\s*=)\s*(?:fp|fastifyPlugin|fastifyplugin)\s*(?:<[^>]*>)?\s*\(`)
	autoloadModule  = relazy.New(`^(?:@fastify/autoload|fastify-autoload)$`)
	jsHereDir       = relazy.New(`\b__dirname\b|\bimport\.meta\.(?:url|dirname)\b`)
	jsTextLiteral   = relazy.New(`'([^'\\]*)'|"([^"\\]*)"`)
)

func (r *JSRouters) readReExport(t string) {
	if !strings.HasPrefix(t, "export") {
		if strings.Contains(t, "require(") && (strings.Contains(t, "exports") || !strings.Contains(t, "const ") && !strings.Contains(t, "var ") && !strings.Contains(t, "let ")) {
			for _, m := range jsExportRequire.FindAllStringSubmatch(t, -1) {
				if m[1] != "exports" {
					r.passOn(m[1], JSImport{Module: m[2]})
				}
			}
		}
		return
	}
	if m := jsReExportAll.FindStringSubmatch(t); m != nil {
		r.Stars = append(r.Stars, m[1])
		return
	}
	m := jsReExport.FindStringSubmatch(t)
	if m == nil {
		return
	}
	for _, p := range pairs(m[1], " as ") {
		imp := JSImport{Module: m[2], Name: p[0]}
		if imp.Name == "default" {
			imp.Name = ""
		}
		name := p[1]
		if name == "default" {
			name = ""
		}
		r.passOn(name, imp)
	}
}

func (r *JSRouters) passOn(name string, imp JSImport) {
	if r.ReExports == nil {
		r.ReExports = map[string]JSImport{}
	}
	r.ReExports[name] = imp
}

// PassedOn is the module an export comes from when this one only passes it
// on: `export { users } from './users'`, or an import exported again. stars
// are the modules it may come from by `export *`.
func (r JSRouters) PassedOn(export string) (from JSImport, ok bool, stars []string) {
	if imp, ok := r.ReExports[export]; ok {
		return imp, true, nil
	}
	if imp, ok := r.Imports[r.RouterFor(export)]; ok {
		return imp, true, nil
	}
	if export != "" && r.RouterFor(export) == "" {
		return JSImport{}, false, r.Stars
	}
	return JSImport{}, false, nil
}

// jsMadeForOthers is the routers of a file that only another file can mount:
// made here, exported, and mounted on nothing here. An application is not
// one, nor is a router that stays in its file.
func jsMadeForOthers(src string, r JSRouters) map[string]bool {
	if !strings.Contains(src, "Router") {
		return nil
	}
	exported := map[string]bool{r.Default: true}
	for _, local := range r.Exports {
		exported[local] = true
	}
	if jsExportsClass.MatchString(src) {
		for _, m := range jsThisRouter.FindAllStringSubmatch(src, -1) {
			exported[m[1]] = true
		}
	}
	delete(exported, "")
	out := map[string]bool{}
	for _, m := range jsBinding.FindAllStringSubmatch(src, -1) {
		if exported[m[1]] && jsRouterMade.MatchString(strings.TrimSpace(m[2])) {
			out[m[1]] = true
		}
	}
	return out
}

// jsAutoloads reads the directories a file hands to @fastify/autoload. A
// directory that is not written with literals is left out: its plugins cannot
// be told.
func jsAutoloads(v *codeView, consts *constSet, imports map[string]JSImport) []JSAutoload {
	if !strings.Contains(v.src, "autoload") {
		return nil
	}
	var out []JSAutoload
	for _, c := range v.allCalls() {
		if c.Name != "register" || c.RecvStart >= c.NameStart || len(c.Args) != 2 {
			continue
		}
		name := strings.TrimSpace(v.arg(c.Args[0]))
		module := imports[name].Module
		if m := jsInlineRequire.FindStringSubmatch(name); m != nil {
			module = m[1]
		}
		if !autoloadModule.MatchString(module) {
			continue
		}
		expr, ok := jsObjectValue(v, c.Args[1], "dir")
		if !ok || !jsHereDir.MatchString(expr) {
			continue
		}
		dir := "."
		for _, m := range jsTextLiteral.FindAllStringSubmatch(expr, -1) {
			dir = path.Join(dir, m[1]+m[2])
		}
		a := JSAutoload{Parent: strings.TrimPrefix(v.recv(c), "this."), Dir: dir}
		if opts, ok := jsObjectArg(v, c.Args[1], "options"); ok {
			if prefix, ok := jsObjectValue(v, opts, "prefix"); ok {
				a.Prefix = consts.path(prefix).val
			}
		}
		if val, ok := jsObjectValue(v, c.Args[1], "dirNameRoutePrefix"); ok {
			if a.NoDirPrefix = val == "false"; !a.NoDirPrefix && val != "true" {
				continue // a function names each directory's prefix
			}
		}
		if val, ok := jsObjectValue(v, c.Args[1], "routeParams"); ok {
			a.RouteParams = val == "true"
		}
		out = append(out, a)
	}
	return out
}

// PrefixOf is the prefix of the plugin at a path relative to the directory: the names of the
// directories it is in.
func (a JSAutoload) PrefixOf(rel string, own bool) string {
	prefix := a.Prefix
	dir := path.Dir(rel)
	if own || a.NoDirPrefix || dir == "." {
		return prefix
	}
	for _, seg := range strings.Split(dir, "/") {
		if a.RouteParams && strings.HasPrefix(seg, "_") {
			seg = ":" + seg[1:]
		}
		prefix = joinRoutePath(prefix, seg)
	}
	return prefix
}
