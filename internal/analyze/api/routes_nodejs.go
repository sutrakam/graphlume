package api

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Routes that JS servers declare without Express: raw node:http dispatch,
// Hono apps and Expo Router API routes.

var (
	nodeHTTPImport = relazy.New(`['"](?:node:)?https?['"]`)
	nodeHTTPPath   = relazy.New(`\b(?:pathname|url\.pathname|req\.url|request\.url|path)\s*===?\s*['"](/[^'"?]*)['"]`)
	nodeHTTPVerb   = relazy.New(`\bmethod\s*===?\s*['"]([A-Za-z]+)['"]`)

	honoImport = relazy.New(`['"]hono(?:/[\w-]+)?['"]`)
	honoRoute  = relazy.New(`\b([A-Za-z_$][\w$]*)\s*\.\s*route\s*\(\s*['"]([^'"]*)['"]\s*,\s*([A-Za-z_$][\w$]*)\s*\)`)
	honoOn     = relazy.New(`\b[A-Za-z_$][\w$]*\s*\.\s*on\s*\(\s*['"](\w+)['"]\s*,\s*['"]([^'"]+)['"]`)

	expoAPIFile = relazy.New(`^(.*)\+api\.(?:ts|tsx|js|jsx|mjs)$`)
)

// extractNodeHTTP reads `req.method === 'GET' && pathname === '/x'`: the verb
// and the path must be compared on the same line, and the file must import
// node:http (or http/https), so an unrelated comparison is not a route.
func extractNodeHTTP(lines []string) []Route {
	if !nodeHTTPImport.MatchString(strings.Join(lines, "\n")) {
		return nil
	}
	var out []Route
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "*") {
			continue
		}
		pm := nodeHTTPPath.FindStringSubmatch(t)
		vm := nodeHTTPVerb.FindStringSubmatch(t)
		if pm == nil || vm == nil {
			continue
		}
		verb := strings.ToUpper(vm[1])
		if !httpMethods[verb] {
			continue
		}
		out = append(out, Route{
			Method: verb, Path: pm[1], Framework: FrameworkNodeHTTP,
			Line: i + 1, Confidence: model.ConfidenceHigh,
		})
	}
	return out
}

// extractHono reads Hono apps. The call shapes are Express's (`app.get('/x',
// handler)`), so the routes come from there once the file is proven to import
// Hono; `app.route('/prefix', sub)` prefixes the sub-app's routes within the
// file, and `app.on('GET', '/x', h)` is read directly.
func extractHono(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !honoImport.MatchString(src) {
		return nil
	}
	prefixes := map[string]string{}
	for _, m := range honoRoute.FindAllStringSubmatch(src, -1) {
		prefixes[m[3]] = joinRoutePath(prefixes[m[1]], m[2])
	}
	receivers := ExpressRouters([]byte(src)).Receivers
	var out []Route
	for _, r := range extractExpress(lines) {
		r.Framework = FrameworkHono
		if pfx := prefixes[receivers[r.Line]]; pfx != "" {
			r.Path = joinRoutePath(pfx, r.Path)
		}
		out = append(out, r)
	}
	for i, line := range lines {
		if m := honoOn.FindStringSubmatch(line); m != nil && httpMethods[strings.ToUpper(m[1])] {
			out = append(out, Route{
				Method: strings.ToUpper(m[1]), Path: m[2], Framework: FrameworkHono,
				Line: i + 1, Confidence: model.ConfidenceHigh,
			})
		}
	}
	return out
}

// extractExpo reads Expo Router API routes: app/**/name+api.ts exporting one
// function per verb. The path comes from the directories and the file name.
func extractExpo(path string, lines []string) []Route {
	segs := strings.Split(strings.ReplaceAll(path, `\`, "/"), "/")
	m := expoAPIFile.FindStringSubmatch(segs[len(segs)-1])
	if m == nil {
		return nil
	}
	app := lastIndexOf(segs[:len(segs)-1], "app")
	if app < 0 {
		return nil
	}
	dirs := append([]string{}, segs[app+1:len(segs)-1]...)
	if m[1] != "index" {
		dirs = append(dirs, m[1])
	}
	urlPath := nextURL(dirs)
	var out []Route
	for i, l := range lines {
		t := strings.TrimSpace(l)
		var verb string
		if vm := nextVerbFunc.FindStringSubmatch(t); vm != nil {
			verb = vm[1]
		} else if vm := nextVerbConst.FindStringSubmatch(t); vm != nil {
			verb = vm[1]
		}
		if !httpMethods[verb] {
			continue
		}
		out = append(out, Route{
			Method: verb, Path: urlPath, Handler: verb, Framework: FrameworkExpo,
			Line: i + 1, Confidence: model.ConfidenceHigh,
		})
	}
	return out
}
