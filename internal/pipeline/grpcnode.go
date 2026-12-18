package pipeline

import (
	"context"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// BindNodeGRPCServices binds the rpcs of a .proto service to the functions a
// Node server hands grpc-js for them:
//
//	server.addService(shopProto.CurrencyService.service, { getSupportedCurrencies, convert });
//	server.addService(pkg.PaymentService.service, { charge: Server.ChargeServiceHandler.bind(this) });
//
// The map's keys are the rpc names in lower camel case (or as written, with
// keepCase), its values the handlers, declared in the same file. The name
// binder looks for a function called like the rpc and finds none, or one
// the handler only calls.
func BindNodeGRPCServices(ctx context.Context, reg *registry.Registry, runID int64) (int, error) {
	files, err := reg.JSFilesMatching(ctx, runID, `content : "addservice"`)
	if err != nil || len(files) == 0 {
		return 0, err
	}
	type site struct {
		file string
		h    api.GRPCNodeHandler
	}
	bySvc := map[string][]site{}
	var jsPaths []string
	for _, f := range files {
		if capability.IsTestPath(f.Path) {
			continue
		}
		hs := api.GRPCNodeHandlers([]byte(f.Content))
		for _, h := range hs {
			bySvc[h.Service] = append(bySvc[h.Service], site{f.Path, h})
		}
		if len(hs) > 0 {
			jsPaths = append(jsPaths, f.Path)
		}
	}
	if len(bySvc) == 0 {
		return 0, nil
	}
	paths, err := reg.FilePaths(ctx, runID)
	if err != nil {
		return 0, err
	}
	var protos []string
	for _, p := range paths {
		if strings.HasSuffix(p, ".proto") {
			protos = append(protos, p)
		}
	}
	rpcs, _, err := reg.SymbolsOfFiles(ctx, runID, protos)
	if err != nil {
		return 0, err
	}
	funcs, funcPath, err := reg.SymbolsOfFiles(ctx, runID, jsPaths)
	if err != nil {
		return 0, err
	}
	byName := map[[2]string][]int64{}
	for _, s := range funcs {
		if s.Kind == model.KindFunction || s.Kind == model.KindMethod {
			k := [2]string{funcPath[s.ID], s.Name}
			byName[k] = append(byName[k], s.ID)
		}
	}
	var edges []model.Edge
	for _, e := range rpcs {
		if e.Kind != model.KindEndpoint {
			continue
		}
		rest, ok := strings.CutPrefix(e.Name, "RPC /")
		if !ok {
			continue
		}
		svc, method, ok := strings.Cut(rest, "/")
		if !ok {
			continue
		}
		for _, st := range bySvc[svc] {
			if st.h.Key != method && !strings.EqualFold(st.h.Key, method) {
				continue
			}
			ids := byName[[2]string{st.file, st.h.Handler}]
			if len(ids) != 1 {
				continue
			}
			edges = append(edges, model.Edge{
				SrcID: e.ID, DstID: ids[0], Kind: model.EdgeExposes,
				Confidence: model.ConfidenceHigh,
				Evidence: model.Evidence{
					FilePath: st.file,
					Range:    model.Range{Start: model.Position{Line: st.h.Line}},
					Source:   model.SourceSourceCode,
					Detail:   "handler named in the server's addService map for " + svc,
				},
			})
		}
	}
	return reg.AddResolvedEdges(ctx, runID, edges)
}
