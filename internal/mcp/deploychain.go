package mcp

import (
	"context"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// deploymentUnitKind is infra.KindUnit, the kind of a compose service,
// Dockerfile stage, workload or CI job.
const deploymentUnitKind = "deployment_unit"

// deployWhy renders the deploy chain of a deployment unit for its row in
// symbol and definition: the Dockerfile stage that builds a compose service
// and the file that stage starts, the services a stage builds, the files a
// stage or a CI job runs. "" for any other definition, or a unit with no such
// edge. The edges are pipeline.bindDeployChain's; low ones are left out.
func (s *Server) deployWhy(ctx context.Context, runID int64, sym registry.SymbolHit) string {
	if sym.Kind != deploymentUnitKind {
		return ""
	}
	const max = 8
	floor := registry.EdgeFilter{MinConfidence: model.ConfidenceMedium}
	var parts []string
	builtBy := floor
	builtBy.Kinds = []string{string(model.EdgeBuilds)}
	in, err := s.deps.Registry.IncomingEdges(ctx, runID, sym.ID, max, builtBy)
	if err != nil {
		return ""
	}
	for _, e := range in {
		if e.Source != string(model.SourceConfig) {
			continue
		}
		p := "built by " + e.SrcPath + " stage " + e.SrcName
		if runs := s.unitRuns(ctx, runID, e.SrcID, floor); len(runs) > 0 {
			p += ", which runs " + strings.Join(runs, ", ")
		}
		parts = append(parts, p)
	}
	builds := floor
	builds.Kinds = []string{string(model.EdgeBuilds)}
	out, err := s.deps.Registry.OutgoingEdges(ctx, runID, sym.ID, max, builds)
	if err == nil {
		for _, e := range out {
			// The evidence of a compose build is the compose file the
			// service is declared in.
			if e.Source == string(model.SourceConfig) && strings.HasPrefix(e.Detail, "compose build") {
				parts = append(parts, "builds service "+e.DstName+" ("+e.EvidenceFile+")")
			}
		}
	}
	if runs := s.unitRuns(ctx, runID, sym.ID, floor); len(runs) > 0 {
		parts = append(parts, "runs "+strings.Join(runs, ", "))
	}
	return strings.Join(parts, "; ")
}

// unitRuns lists the files a unit's CALLS edges reach, with their evidence.
func (s *Server) unitRuns(ctx context.Context, runID, unitID int64, floor registry.EdgeFilter) []string {
	f := floor
	f.Kinds = []string{string(model.EdgeCalls)}
	out, err := s.deps.Registry.OutgoingEdges(ctx, runID, unitID, 8, f)
	if err != nil {
		return nil
	}
	var runs []string
	for _, e := range out {
		// The far end is a file's top-level node, named by its path.
		r, ok := strings.CutPrefix(e.DstName, "(top level of ")
		if e.Source != string(model.SourceConfig) || !ok {
			continue
		}
		r = strings.TrimSuffix(r, ")")
		if e.Detail != "" {
			r += " (" + e.Detail + ", " + e.Confidence + ")"
		}
		runs = append(runs, r)
	}
	return runs
}
