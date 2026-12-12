package api

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

var (
	// The receiver of `.route({...})` is proven by the file naming Fastify
	// itself; any other object may have a method of that name.
	fastifyImport = relazy.New(`['"](?:fastify|@fastify/[\w-]+)['"]`)
	fastifyRoute  = relazy.New(`\b[A-Za-z_$][\w$]*\s*\.\s*route\s*\(\s*\{`)
	fastifyURL    = relazy.New(`\b(?:url|path)\s*:\s*['"]([^'"]+)['"]`)
	fastifyMethod = relazy.New(`\bmethod\s*:\s*(?:\[([^\]]*)\]|['"](\w+)['"])`)
	fastifyHandle = relazy.New(`\bhandler\s*:\s*([A-Za-z_$][\w$.]*)`)
)

// extractFastify reads `fastify.route({ method, url, handler })`. A route
// without a literal url or a literal method is not reported.
func extractFastify(lines []string) []Route {
	if !fastifyImport.MatchString(strings.Join(lines, "\n")) {
		return nil
	}
	var out []Route
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		if !fastifyRoute.MatchString(trimmed) {
			continue
		}
		obj, _ := readBalancedParen(lines, i, 40)
		um := fastifyURL.FindStringSubmatch(obj)
		mm := fastifyMethod.FindStringSubmatch(obj)
		if um == nil || mm == nil || strings.Contains(um[1], "${") {
			continue
		}
		methods := mm[2:3]
		if mm[1] != "" {
			methods = nil
			for _, q := range quotedString.FindAllStringSubmatch(strings.ReplaceAll(mm[1], "'", `"`), -1) {
				methods = append(methods, q[1])
			}
		}
		handler := ""
		if hm := fastifyHandle.FindStringSubmatch(obj); hm != nil && hm[1] != "async" && hm[1] != "function" {
			handler = lastIdent(hm[1])
		}
		for _, m := range methods {
			verb := strings.ToUpper(m)
			if !httpMethods[verb] {
				continue
			}
			out = append(out, Route{
				Method: verb, Path: um[1], Handler: handler,
				Framework: FrameworkFastify, Line: i + 1, Confidence: model.ConfidenceHigh,
			})
		}
	}
	return out
}
