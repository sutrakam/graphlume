package mcp

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
)

// A task that names a route: "GET /api/users/{id}", or a path alone after a
// word that says it is one ("the /health endpoint", "route /x").
var (
	taskMethodRoute = regexp.MustCompile(`(?i)\b(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+(/[^\s"'` + "`" + `,;)]*)`)
	taskBareRoute   = regexp.MustCompile(`(?i)\b(?:route|endpoint|url|path)s?\s+(/[^\s"'` + "`" + `,;)]*)|(?:^|\s)(/[^\s"'` + "`" + `,;)]*)\s+(?:route|endpoint|handler)s?\b`)
	routeParamSeg   = regexp.MustCompile(`^(?::.+|\{.+\}|<.+>|\[.+\]|\*.*)$`)
)

// taskRoute is the route a task names, with its method ("" when none).
type taskRoute struct {
	method, path string
}

// routeInTask reads the first route a task names, or reports none.
func routeInTask(task string) (taskRoute, bool) {
	if m := taskMethodRoute.FindStringSubmatch(task); m != nil {
		return taskRoute{method: strings.ToUpper(m[1]), path: strings.TrimRight(m[2], "?.!:")}, true
	}
	if m := taskBareRoute.FindStringSubmatch(task); m != nil {
		p := m[1]
		if p == "" {
			p = m[2]
		}
		p = strings.TrimRight(p, "?.!:")
		last := p[strings.LastIndexByte(p, '/')+1:]
		if strings.Contains(last, ".") || len(p) < 2 {
			// A file path, not a route.
			return taskRoute{}, false
		}
		return taskRoute{path: p}, true
	}
	return taskRoute{}, false
}

// routeSegments splits a path into segments with every parameter spelling
// (`:id`, `{id}`, `<int:id>`, `[id]`, `*`) made one.
func routeSegments(p string) []string {
	p = strings.TrimSpace(p)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	var out []string
	for _, seg := range strings.Split(strings.Trim(p, "/^$"), "/") {
		if seg == "" {
			continue
		}
		if routeParamSeg.MatchString(seg) || strings.HasPrefix(seg, "(?P<") {
			seg = "{}"
		}
		out = append(out, strings.ToLower(seg))
	}
	return out
}

// splitSignature splits an endpoint signature "METHOD /path".
func splitSignature(sig string) (method, path string) {
	sig = strings.TrimSpace(sig)
	if i := strings.IndexByte(sig, ' '); i > 0 && !strings.HasPrefix(sig, "/") {
		return strings.ToUpper(sig[:i]), strings.TrimSpace(sig[i+1:])
	}
	return "", sig
}

func anyMethod(m string) bool {
	switch m {
	case "", "ANY", "ALL", "*", "USE", "MATCH":
		return true
	}
	return false
}

// endpointMatches reports whether an endpoint serves the route asked for. A
// suffix match at a segment boundary counts: an application prefix that the
// index did not compose onto the route must not make a served route read as
// missing.
func endpointMatches(want taskRoute, ep registry.Endpoint) bool {
	method, path := splitSignature(ep.Signature)
	if want.method != "" && !anyMethod(method) && method != want.method {
		return false
	}
	w, g := routeSegments(want.path), routeSegments(path)
	if len(g) == 0 || len(w) == 0 {
		return len(g) == 0 && len(w) == 0
	}
	// The shorter of the two is aligned with the end of the longer: the task
	// may name a prefix the index did not compose (/api/articles against
	// /articles), or leave out one it did (/tags against /api/tags).
	short, long := g, w
	if len(w) < len(g) {
		short, long = w, g
	}
	off := len(long) - len(short)
	if off > 0 && short[0] == "{}" {
		// A path that starts with a parameter would match the tail of any
		// other: only a literal first segment anchors a suffix match.
		return false
	}
	for i := range short {
		gi, wi := g[i+len(g)-len(short)], w[i+len(w)-len(short)]
		// A parameter in the route accepts any value the task wrote; a
		// parameter in the task is only served by a parameter.
		if gi != wi && gi != "{}" {
			return false
		}
	}
	return true
}

// nearestEndpoints are up to n endpoints sharing the longest leading run of
// segments with the route asked for.
func nearestEndpoints(want taskRoute, eps []registry.Endpoint, n int) []string {
	w := routeSegments(want.path)
	type scored struct {
		sig   string
		score int
	}
	var all []scored
	seen := map[string]bool{}
	for _, ep := range eps {
		if seen[ep.Signature] {
			continue
		}
		seen[ep.Signature] = true
		_, path := splitSignature(ep.Signature)
		g := routeSegments(path)
		k := 0
		for k < len(g) && k < len(w) && (g[k] == w[k] || g[k] == "{}" || w[k] == "{}") {
			k++
		}
		if k > 0 {
			all = append(all, scored{ep.Signature, k})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		return all[i].sig < all[j].sig
	})
	var out []string
	for i := 0; i < len(all) && i < n; i++ {
		out = append(out, all[i].sig)
	}
	return out
}

// applyAbsentRoute leads a context answer with what the index knows when the
// task names a route no indexed endpoint serves: the neighbouring routes the
// pack lists are not that route, and must not read as an answer about it.
func (s *Server) applyAbsentRoute(ctx context.Context, runID int64, task string, resp *Response) {
	want, ok := routeInTask(task)
	if !ok {
		return
	}
	eps, err := s.endpointReport(ctx, runID)
	if err != nil || len(eps) == 0 {
		return
	}
	for _, ep := range eps {
		if endpointMatches(want, ep) {
			return
		}
	}
	asked := strings.TrimSpace(want.method + " " + want.path)
	lead := fmt.Sprintf("No endpoint %s is indexed among the %d endpoint(s) of this repository.", asked, len(eps))
	if near := nearestEndpoints(want, eps, 3); len(near) > 0 {
		lead = fmt.Sprintf("No endpoint %s is indexed; nearest: %s.", asked, strings.Join(near, ", "))
	}
	reason := lead + " The items below are code the task's words led to, not a handler of that route; " +
		"a route registered in a way the route readers do not recognise is also absent from the index."
	if resp.Reliability == nil || resp.Reliability.Level != ReliabilityNone {
		prev := resp.Reliability
		resp.Reliability = &Reliability{Level: ReliabilityNone, Lead: lead, Reasons: []string{reason}}
		if prev != nil {
			resp.Reliability.Reasons = append(resp.Reliability.Reasons, prev.Reasons...)
			resp.Reliability.language = prev.language
		}
		return
	}
	// Already UNKNOWN for another reason: the absent route still goes first,
	// since it is the one the question was about.
	resp.Reliability.Lead = strings.TrimSuffix(lead, ".") + "; " + resp.Reliability.Lead
	resp.Reliability.Reasons = append([]string{reason}, resp.Reliability.Reasons...)
}
