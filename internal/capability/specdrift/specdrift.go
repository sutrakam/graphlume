// Package specdrift compares a run's OpenAPI operations with the routes its
// code serves: which operations no route serves, and which routes no
// operation declares. The matching rule is openapi.Match's; this package
// decides which routes each spec may judge (its scope) and hands Match the two
// sides. The pass that links operations to their handlers
// (pipeline.LinkSpecsAndDecisions) matches through the same Analyse, so a
// route counts as served by one rule everywhere.
//
// A spec judges only the routes in its scope: under its base path (Swagger
// basePath, or the first server URL's path) when it declares one, else in its
// service directory, the nearest directory above the spec that holds a route
// (the whole repository when none does). In a repository with one service
// per directory, each service's spec judges that service alone. A route no
// spec's scope covers is neither served nor undocumented.
package specdrift

import (
	"context"
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/analyze/openapi"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// LiveRoutes is the routes of endpoints as openapi.Match reads them: every
// endpoint outside test code, once.
func LiveRoutes(endpoints []registry.Endpoint) []openapi.Route {
	var out []openapi.Route
	seen := map[int64]bool{}
	for _, e := range endpoints {
		if seen[e.SymbolID] || capability.IsTestPath(e.FilePath) {
			continue
		}
		method, p, ok := strings.Cut(e.Signature, " ")
		if !ok || method == "PAGE" {
			// A client-side page route (api.UIRouteMethod) is no HTTP
			// operation an OpenAPI spec could describe.
			continue
		}
		seen[e.SymbolID] = true
		out = append(out, openapi.Route{ID: e.SymbolID, Method: method, Path: p, File: e.FilePath})
	}
	return out
}

// OperationOf reads an operation node back into what openapi.Match needs.
func OperationOf(s registry.SymbolHit) openapi.Operation {
	method, p, _ := strings.Cut(s.Name, " ")
	base, schemas := openapi.DecodeDoc(s.Doc)
	return openapi.Operation{Method: method, Path: p, OperationID: s.Signature, Line: s.StartLine,
		EndLine: s.EndLine, Base: base, Schemas: schemas}
}

// Drift is where the OpenAPI specs of a run and its code disagree.
type Drift struct {
	// Operations is how many operations the specs declare; zero means the
	// run has no spec and the fields below are empty.
	Operations int
	// SpecOnly are the operation nodes no route in their spec's scope serves.
	SpecOnly []registry.SymbolHit
	// Undocumented holds the endpoint symbol ids of the routes some spec's
	// scope covers that no operation of any spec declares.
	Undocumented map[int64]bool
}

// ServiceDir is the scope of a spec with no base path: the nearest directory
// at or above the spec's own that holds one of routeFiles, "" (the whole
// repository) when none does.
func ServiceDir(specFile string, routeFiles []string) string {
	for d := path.Dir(specFile); d != "." && d != "/" && d != ""; d = path.Dir(d) {
		for _, f := range routeFiles {
			if strings.HasPrefix(f, d+"/") {
				return d
			}
		}
	}
	return ""
}

// inScope reports whether a spec with base path base and service directory
// dir judges route r.
func inScope(base, dir string, r openapi.Route) bool {
	if base != "" {
		t, b := openapi.Template(r.Path), openapi.Template(base)
		return t == b || strings.HasPrefix(t, strings.TrimSuffix(b, "/")+"/")
	}
	return dir == "" || strings.HasPrefix(r.File, dir+"/")
}

// Analyse matches each operation node with the routes of endpoints in its
// spec's scope, and reports the drift: the operations no route serves, and
// the routes some spec covers that no operation declares. Matches is keyed by
// operation symbol id.
func Analyse(ops []registry.SymbolHit, endpoints []registry.Endpoint) (map[int64][]openapi.RouteMatch, Drift) {
	if len(ops) == 0 {
		return nil, Drift{}
	}
	routes := LiveRoutes(endpoints)
	files := make([]string, 0, len(routes))
	for _, r := range routes {
		files = append(files, r.File)
	}
	dirOf := map[string]string{}
	matches := map[int64][]openapi.RouteMatch{}
	d := Drift{Operations: len(ops), Undocumented: map[int64]bool{}}
	covered, served := map[int64]bool{}, map[int64]bool{}
	for _, s := range ops {
		op := OperationOf(s)
		dir, ok := dirOf[s.FilePath]
		if !ok {
			dir = ServiceDir(s.FilePath, files)
			dirOf[s.FilePath] = dir
		}
		var scoped []openapi.Route
		for _, r := range routes {
			if inScope(op.Base, dir, r) {
				scoped = append(scoped, r)
				covered[r.ID] = true
			}
		}
		ms := openapi.Match(op, scoped)
		matches[s.ID] = ms
		if len(ms) == 0 {
			d.SpecOnly = append(d.SpecOnly, s)
		}
		for _, m := range ms {
			served[m.Route.ID] = true
		}
	}
	// A route not fully read may be the one a spec declares, under the part of
	// its path the index could not read. One whose router no code was found to
	// mount has a whole path, short of a prefix at most.
	unread := map[int64]bool{}
	for _, e := range endpoints {
		unread[e.SymbolID] = e.Note != "" && (e.Note != api.UnfoundMountDoc || declaredUnderPrefix(ops, e.Signature))
	}
	for _, r := range routes {
		if covered[r.ID] && !served[r.ID] && !unread[r.ID] {
			d.Undocumented[r.ID] = true
		}
	}
	return matches, d
}

// declaredUnderPrefix reports whether some operation is the route signature
// ("GET /all") names with a prefix in front of its path.
func declaredUnderPrefix(ops []registry.SymbolHit, signature string) bool {
	method, p, _ := strings.Cut(signature, " ")
	tail := openapi.Template(p)
	for _, s := range ops {
		op := OperationOf(s)
		if method != "ANY" && !strings.EqualFold(method, op.Method) {
			continue
		}
		if tail == "/" || strings.HasSuffix("/"+strings.TrimPrefix(openapi.Template(op.Base+op.Path), "/"), "/"+strings.TrimPrefix(tail, "/")) {
			return true
		}
	}
	return false
}

// Report reads the run's OpenAPI operations and analyses them against the
// routes of endpoints (EndpointReport's, narrowed by the caller to the ones
// it lists).
func Report(ctx context.Context, reg *registry.Registry, runID int64, endpoints []registry.Endpoint) (Drift, error) {
	nodes, err := reg.DocNodes(ctx, runID)
	if err != nil {
		return Drift{}, err
	}
	var ops []registry.SymbolHit
	for _, n := range nodes {
		if n.Kind == string(model.KindOperation) {
			ops = append(ops, n)
		}
	}
	_, d := Analyse(ops, endpoints)
	return d, nil
}
