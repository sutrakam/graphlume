// Package specdrift compares a run's OpenAPI operations with the routes its
// code serves: which operations no route serves, and which routes no
// operation declares. The matching rule is openapi.Match's; this package
// reads the run and hands it the two sides. The pass that links operations to
// their handlers (pipeline.LinkSpecsAndDecisions) reads the routes through the
// same LiveRoutes, so a route counts as served by one rule everywhere.
package specdrift

import (
	"context"
	"strings"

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
		if !ok {
			continue
		}
		seen[e.SymbolID] = true
		out = append(out, openapi.Route{ID: e.SymbolID, Method: method, Path: p})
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
	// SpecOnly are the operation nodes no route serves.
	SpecOnly []registry.SymbolHit
	// Undocumented holds the endpoint symbol ids of the routes no operation
	// declares.
	Undocumented map[int64]bool
}

// Report compares the run's OpenAPI operations with the routes of endpoints
// (EndpointReport's, narrowed by the caller to the ones it lists).
func Report(ctx context.Context, reg *registry.Registry, runID int64, endpoints []registry.Endpoint) (Drift, error) {
	ops, err := reg.SymbolsOfKind(ctx, runID, string(model.KindOperation))
	if err != nil || len(ops) == 0 {
		return Drift{}, err
	}
	routes := LiveRoutes(endpoints)
	d := Drift{Operations: len(ops), Undocumented: map[int64]bool{}}
	served := map[int64]bool{}
	for _, s := range ops {
		ms := openapi.Match(OperationOf(s), routes)
		if len(ms) == 0 {
			d.SpecOnly = append(d.SpecOnly, s)
		}
		for _, m := range ms {
			served[m.Route.ID] = true
		}
	}
	for _, rt := range routes {
		if !served[rt.ID] {
			d.Undocumented[rt.ID] = true
		}
	}
	return d, nil
}
