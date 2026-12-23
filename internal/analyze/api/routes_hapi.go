package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- hapi
//
// hapi declares routes as configuration objects: `server.route({ method,
// path, handler })`, or an array of them. The file must import a @hapi
// package; a route without a literal path or method is not reported, and
// method '*' is every method (ANY).
//
// A file that creates the server (`Hapi.server(...)`) has every prefix in
// view: ConfidenceHigh. A plugin's routes are registered with a
// `routes: { prefix }` option chosen where the plugin is registered:
// ConfidenceMedium.

var (
	hapiImport = relazy.New(`['"](?:@hapi/[\w-]+|hapi)['"]`)
	hapiServer = relazy.New(`\bHapi\s*\.\s*server\s*\(|\bnew\s+Hapi\s*\.\s*Server\s*\(`)
	hapiRoute  = relazy.New(`\b[A-Za-z_$][\w$]*\s*\.\s*route\s*\(`)
	hapiPath   = relazy.New(`\bpath\s*:\s*['"]([^'"]+)['"]`)
	hapiMethod = relazy.New(`\bmethod\s*:\s*(?:\[([^\]]*)\]|['"]([\w*]+)['"])`)
	hapiHandle = relazy.New(`\bhandler\s*:\s*([A-Za-z_$][\w$.]*)`)
)

func extractHapi(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !hapiImport.MatchString(src) {
		return nil
	}
	conf := model.ConfidenceMedium
	if hapiServer.MatchString(src) {
		conf = model.ConfidenceHigh
	}
	var out []Route
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") || !hapiRoute.MatchString(trimmed) {
			continue
		}
		_, end := readBalancedParen(lines, i, 60)
		for _, obj := range hapiObjects(lines, i, end) {
			out = append(out, hapiRoutes(obj.text, obj.line, conf)...)
		}
	}
	return out
}

type hapiObject struct {
	text string
	line int
}

// hapiObjects splits the route call spanning lines[from..to] into its
// top-level `{...}` objects, each with the 1-based line it opens on.
func hapiObjects(lines []string, from, to int) []hapiObject {
	var out []hapiObject
	var cur strings.Builder
	depth, start := 0, 0
	for j := from; j <= to && j < len(lines); j++ {
		for _, r := range lines[j] {
			if r == '{' {
				if depth == 0 {
					start = j + 1
					cur.Reset()
				}
				depth++
			}
			if depth > 0 {
				cur.WriteRune(r)
			}
			if r == '}' && depth > 0 {
				depth--
				if depth == 0 {
					out = append(out, hapiObject{text: cur.String(), line: start})
				}
			}
		}
		if depth > 0 {
			cur.WriteByte(' ')
		}
	}
	return out
}

func hapiRoutes(obj string, line int, conf model.Confidence) []Route {
	pm := hapiPath.FindStringSubmatch(obj)
	mm := hapiMethod.FindStringSubmatch(obj)
	if pm == nil || mm == nil {
		return nil
	}
	methods := mm[2:3]
	if mm[1] != "" {
		methods = nil
		for _, q := range quotedString.FindAllStringSubmatch(strings.ReplaceAll(mm[1], "'", `"`), -1) {
			methods = append(methods, q[1])
		}
	}
	handler := ""
	if hm := hapiHandle.FindStringSubmatch(obj); hm != nil && hm[1] != "async" && hm[1] != "function" {
		handler = lastIdent(hm[1])
	}
	var out []Route
	for _, m := range methods {
		verb := strings.ToUpper(m)
		if verb == "*" {
			verb = ""
		} else if !httpMethods[verb] {
			continue
		}
		out = append(out, Route{
			Method: verb, Path: pm[1], Handler: handler,
			Framework: FrameworkHapi, Line: line, Confidence: conf,
		})
	}
	return out
}
