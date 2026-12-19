package pipeline

import (
	"context"
	"regexp"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// RTK Query hooks.
//
// createApi generates a hook per endpoint, named after it:
// getPost -> useGetPostQuery and useLazyGetPostQuery, addNewPost ->
// useAddNewPostMutation. A file destructures them from the api
// (`export const { useGetPostQuery } = apiSlice`), and code calls the hook, so
// the endpoint itself (parse/lang_javascript.go, refineEndpointPair) has no
// caller. bindRTKHooks links each hook the api's file defines to the endpoint
// of the same file it is named after:
//
//	useGetPostQuery -CALLS-> getPost   high
var rtkEndpointLine = regexp.MustCompile(`^\s*([A-Za-z_$][\w$]*)\s*:\s*[A-Za-z_$][\w$]*\.(query|mutation|infiniteQuery)\s*\(`)

func bindRTKHooks(ctx context.Context, r *registry.Registry, runID int64) (int, error) {
	paths, err := r.FilesReferencing(ctx, runID, "createApi", []string{"javascript", "typescript", "tsx"})
	if err != nil || len(paths) == 0 {
		return 0, err
	}
	files, err := r.RunFilePaths(ctx, runID)
	if err != nil {
		return 0, err
	}
	var out []model.Edge
	for _, p := range paths {
		src, err := r.FileContent(ctx, runID, p)
		if err != nil {
			continue
		}
		lines := strings.Split(src, "\n")
		syms, err := r.FileSymbols(ctx, files[p])
		if err != nil {
			return 0, err
		}
		type endpoint struct {
			id   int64
			line int
			verb string
		}
		endpoints := map[string]endpoint{}
		for _, s := range syms {
			if s.Kind != string(model.KindFunction) || s.StartLine < 1 || s.StartLine > len(lines) {
				continue
			}
			if m := rtkEndpointLine.FindStringSubmatch(lines[s.StartLine-1]); m != nil && m[1] == s.Name {
				endpoints[s.Name] = endpoint{id: s.ID, line: s.StartLine, verb: m[2]}
			}
		}
		if len(endpoints) == 0 {
			continue
		}
		hooks := map[string]string{}
		for name, e := range endpoints {
			cap := strings.ToUpper(name[:1]) + name[1:]
			switch e.verb {
			case "mutation":
				hooks["use"+cap+"Mutation"] = name
			case "infiniteQuery":
				hooks["use"+cap+"InfiniteQuery"] = name
			default:
				hooks["use"+cap+"Query"] = name
				hooks["useLazy"+cap+"Query"] = name
				hooks["use"+cap+"QueryState"] = name
			}
		}
		for _, s := range syms {
			name, ok := hooks[s.Name]
			if !ok || s.Kind == string(model.KindFunction) {
				continue
			}
			e := endpoints[name]
			out = append(out, model.Edge{SrcID: s.ID, DstID: e.id, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
				Evidence: model.Evidence{FilePath: p, Range: model.Range{Start: model.Position{Line: e.line}},
					Source: model.SourceSourceCode, Detail: "RTK Query hook of endpoint " + name}})
		}
	}
	return r.AddResolvedEdges(ctx, runID, out)
}
