package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Vapor (Swift)
//
// Vapor spells a path as separate string segments: `app.get("users", ":id")`
// is GET /users/:id. `let api = app.grouped("api")` makes a builder whose
// routes share the prefix; a non-string argument to grouped is middleware and
// adds nothing. A route with any non-literal path segment is not reported.
//
// Routes on `app` (or a group rooted at it) have every prefix in view:
// ConfidenceHigh. Routes in a RouteCollection's boot(routes:) are registered
// by `app.register(collection:)` on a builder this file may not show:
// ConfidenceMedium.

var (
	vaporImport = relazy.New(`(?m)^\s*import\s+Vapor\b`)
	vaporGroup  = relazy.New(`\b(?:let|var)\s+(\w+)\s*=\s*(\w+)\s*\.\s*grouped\s*\(([^)]*)\)`)
	vaporVerb   = relazy.New(`\b(\w+)\s*\.\s*(get|post|put|patch|delete)\s*\(([^)]*)\)`)
	vaporBare   = relazy.New(`\b(\w+)\s*\.\s*(get|post|put|patch|delete)\s*\{`)
	vaporOn     = relazy.New(`\b(\w+)\s*\.\s*on\s*\(\s*\.(GET|POST|PUT|PATCH|DELETE)\s*,?([^)]*)\)`)
	vaporLit    = relazy.New(`^"([^"\\]*)"$`)
	vaporUse    = relazy.New(`^use\s*:\s*(?:self\.)?(\w+)`)
	vaporLabel  = relazy.New(`^\w+\s*:`)
)

// vaporArgs splits a call's arguments into path segments and a handler. ok is
// false when a positional argument is not a string literal.
func vaporArgs(args string) (segs []string, handler string, ok bool) {
	for _, a := range strings.Split(args, ",") {
		a = strings.TrimSpace(a)
		switch {
		case a == "":
		case vaporLit.MatchString(a):
			if s := vaporLit.FindStringSubmatch(a)[1]; s != "" {
				segs = append(segs, s)
			}
		case vaporUse.MatchString(a):
			handler = vaporUse.FindStringSubmatch(a)[1]
		case vaporLabel.MatchString(a):
			// body:, on: and other labelled options are not path segments.
		default:
			return nil, "", false
		}
	}
	return segs, handler, true
}

func extractVapor(lines []string) []Route {
	if !vaporImport.MatchString(strings.Join(lines, "\n")) {
		return nil
	}
	prefix := map[string]string{"app": "", "routes": ""}
	root := map[string]string{"app": "app", "routes": "routes"}
	var out []Route
	add := func(recv, verb, args string, line int) {
		if _, known := root[recv]; !known {
			return
		}
		segs, handler, ok := vaporArgs(args)
		if !ok {
			return
		}
		conf := model.ConfidenceMedium
		if root[recv] == "app" {
			conf = model.ConfidenceHigh
		}
		out = append(out, Route{
			Method: verb, Path: joinRoutePath(prefix[recv], "/"+strings.Join(segs, "/")), Handler: handler,
			Framework: FrameworkVapor, Line: line, Confidence: conf,
		})
	}
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "//") {
			continue
		}
		if m := vaporGroup.FindStringSubmatch(line); m != nil {
			if r, known := root[m[2]]; known {
				var segs []string
				for _, a := range strings.Split(m[3], ",") {
					a = strings.TrimSpace(a)
					if lm := vaporLit.FindStringSubmatch(a); lm != nil {
						if lm[1] != "" {
							segs = append(segs, lm[1])
						}
					} else if strings.HasPrefix(a, `"`) || jsPrefixName.MatchString(a) {
						// A path held in a value (`Paths.base`, "\(v)"); any other
						// expression is middleware.
						segs = append(segs, UnreadPart)
					}
				}
				prefix[m[1]] = joinRoutePath(prefix[m[2]], strings.Join(segs, "/"))
				root[m[1]] = r
			}
			continue
		}
		if m := vaporOn.FindStringSubmatch(line); m != nil {
			add(m[1], m[2], m[3], i+1)
			continue
		}
		if m := vaporVerb.FindStringSubmatch(line); m != nil {
			add(m[1], strings.ToUpper(m[2]), m[3], i+1)
			continue
		}
		if m := vaporBare.FindStringSubmatch(line); m != nil {
			add(m[1], strings.ToUpper(m[2]), "", i+1)
		}
	}
	return out
}
