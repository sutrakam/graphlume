package pipeline

import (
	"context"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// GraphQL schema fields and their resolvers.
//
// A schema field (Launch.isBooked, declared in SDL, see api.SchemaFields) is
// served by the resolver of the same Type.field: a method the parser names
// Launch.isBooked, from a resolver map's entry, a class Launch's method, or a
// root type's. bindGraphQLFields writes
//
//	resolver -IMPLEMENTS-> schema field
//
// high when one method in the run has that qualified name, medium for each
// of several. A field no method of its type resolves (a default resolver,
// reading the property of the parent) has no edge.
func bindGraphQLFields(ctx context.Context, r *registry.Registry, runID int64) (int, error) {
	pairs, err := r.FieldResolvers(ctx, runID, api.SchemaFieldDoc)
	if err != nil || len(pairs) == 0 {
		return 0, err
	}
	byField := map[int64][]registry.FieldResolver{}
	var order []int64
	for _, p := range pairs {
		typeField := p.FieldFQN[strings.LastIndexByte(p.FieldFQN, ':')+1:]
		if !strings.HasSuffix(p.ResolverFQN, ":"+typeField) {
			continue
		}
		if _, seen := byField[p.FieldID]; !seen {
			order = append(order, p.FieldID)
		}
		byField[p.FieldID] = append(byField[p.FieldID], p)
	}
	var out []model.Edge
	for _, id := range order {
		rs := byField[id]
		conf := model.ConfidenceHigh
		if len(rs) > 1 {
			conf = model.ConfidenceMedium
		}
		for _, p := range rs {
			typeField := p.FieldFQN[strings.LastIndexByte(p.FieldFQN, ':')+1:]
			out = append(out, model.Edge{SrcID: p.ResolverID, DstID: p.FieldID, Kind: model.EdgeImplements,
				Confidence: conf,
				Evidence: model.Evidence{FilePath: p.ResolverPath, Range: model.Range{Start: model.Position{Line: p.ResolverLine}},
					Source: model.SourceSourceCode, Detail: "resolves GraphQL field " + typeField}})
		}
	}
	return r.AddResolvedEdges(ctx, runID, out)
}
