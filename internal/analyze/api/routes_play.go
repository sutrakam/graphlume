package api

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Play (Scala/Java)
//
// Play declares routes in conf/routes, one per line: verb, path, controller
// action. `->  /api  api.Routes` mounts a sub-router file (conf/api.routes)
// under a prefix; its own routes are therefore read at ConfidenceMedium, the
// mount being in another file. Comments start with `#` and modifier lines
// with `+`.

var playRoute = relazy.New(`^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+(/\S*)\s+@?([A-Za-z_][\w.$]*)`)

// IsPlayRoutesFile reports whether p is a Play routes file: conf/routes or a
// conf/*.routes sub-router. The file has no extension and no grammar, so the
// pipeline asks this (through analyze.Wants) before reading it.
func IsPlayRoutesFile(p string) bool {
	p = strings.ReplaceAll(p, `\`, "/")
	base := path.Base(p)
	if path.Base(path.Dir(p)) != "conf" {
		return false
	}
	return base == "routes" || strings.HasSuffix(base, ".routes")
}

func extractPlay(p string, lines []string) []Route {
	conf := model.ConfidenceHigh
	if path.Base(strings.ReplaceAll(p, `\`, "/")) != "routes" {
		conf = model.ConfidenceMedium
	}
	var out []Route
	for i, raw := range lines {
		m := playRoute.FindStringSubmatch(strings.TrimSpace(raw))
		if m == nil || !httpMethods[m[1]] {
			continue
		}
		out = append(out, Route{
			Method: m[1], Path: m[2], Handler: lastIdent(m[3]),
			Framework: FrameworkPlay, Line: i + 1, Confidence: conf,
		})
	}
	return out
}
