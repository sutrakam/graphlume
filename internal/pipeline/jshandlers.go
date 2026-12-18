package pipeline

import (
	"context"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// BindJSImportedHandlers binds an Express or Koa route whose handler is a
// name the route file imports to the function that name is, in the file the
// import resolves to:
//
//	const ctrl = require('../controllers').tags   // index.js re-exports tags
//	router.get('/tags', ctrl.get)                  // -> tags-controller.js get
//
// The name binder (registry.BindEndpointHandlers) sees only `get`, which every
// controller declares, and refuses it as ambiguous. Following the import is
// what a reader does: the route file's require or import, then re-exports
// (`module.exports = { tags }` with tags required from another file), then
// the member path, so `ctrl.comments.get` is the get written inside
// `comments: { ... }`. A name that does not resolve to exactly one function
// is left to the name binder.
func BindJSImportedHandlers(ctx context.Context, reg *registry.Registry, runID int64) (int, error) {
	endpoints, err := reg.ExpressEndpoints(ctx, runID)
	if err != nil || len(endpoints) == 0 {
		return 0, err
	}
	byFile := map[string][]registry.EndpointRow{}
	for _, e := range endpoints {
		if !capability.IsTestPath(e.Path) {
			byFile[e.Path] = append(byFile[e.Path], e)
		}
	}
	paths, err := reg.FilePaths(ctx, runID)
	if err != nil {
		return 0, err
	}
	jsFiles := make([]string, 0, len(paths))
	for _, p := range paths {
		if registry.IsJSPath(p) {
			jsFiles = append(jsFiles, p)
		}
	}
	sort.Strings(jsFiles)

	content := map[string]string{}
	text := func(file string) string {
		if c, ok := content[file]; ok {
			return c
		}
		c, _ := reg.FileContent(ctx, runID, file)
		content[file] = c
		return c
	}
	routers := map[string]api.JSRouters{}
	info := func(file string) api.JSRouters {
		if r, ok := routers[file]; ok {
			return r
		}
		r := api.ExpressRouters([]byte(text(file)))
		routers[file] = r
		return r
	}

	type want struct {
		ep      registry.EndpointRow
		file    string
		members []string
	}
	var wants []want
	targets := map[string]bool{}
	for file, eps := range byFile {
		refs := api.JSHandlerRefs([]byte(text(file)))
		if len(refs) == 0 {
			continue
		}
		byLine := map[int]string{}
		for _, r := range refs {
			byLine[r.Line] = r.Expr
		}
		imports := info(file).Imports
		for _, e := range eps {
			expr, ok := byLine[e.Line]
			if !ok {
				continue
			}
			parts := strings.Split(expr, ".")
			imp, ok := imports[parts[0]]
			if !ok {
				continue // declared in this file, or not imported: the name binder's
			}
			members := parts[1:]
			if imp.Name != "" {
				members = append([]string{imp.Name}, members...)
			}
			target := api.ResolveJSModulePath(file, imp.Module, jsFiles)
			target, members = followJSReexports(target, members, info, text, jsFiles)
			if target == "" || target == file {
				continue
			}
			wants = append(wants, want{ep: e, file: target, members: members})
			targets[target] = true
		}
	}
	if len(wants) == 0 {
		return 0, nil
	}
	list := make([]string, 0, len(targets))
	for t := range targets {
		list = append(list, t)
	}
	sort.Strings(list)
	syms, symPath, err := reg.SymbolsOfFiles(ctx, runID, list)
	if err != nil {
		return 0, err
	}
	type cand struct {
		id   int64
		line int
	}
	funcs := map[[2]string][]cand{}
	for _, s := range syms {
		if s.Kind != model.KindFunction && s.Kind != model.KindMethod {
			continue
		}
		k := [2]string{symPath[s.ID], s.Name}
		funcs[k] = append(funcs[k], cand{s.ID, s.Range.Start.Line})
	}

	var edges []model.Edge
	for _, w := range wants {
		name := ""
		keys := w.members
		if len(keys) == 0 {
			name = info(w.file).Default
		} else {
			name, keys = keys[len(keys)-1], keys[:len(keys)-1]
		}
		if name == "" {
			continue
		}
		cands := funcs[[2]string{w.file, name}]
		spans := api.JSObjectSpans([]byte(text(w.file)))
		in := func(line int, spans [][2]int) bool {
			for _, s := range spans {
				if line >= s[0] && line <= s[1] {
					return true
				}
			}
			return false
		}
		var picked []cand
		for _, c := range cands {
			nested := false
			for _, k := range keys {
				if !in(c.line, spans[k]) {
					nested = true // not inside the object the member path names
				}
			}
			if len(keys) == 0 {
				for _, sp := range spans {
					if in(c.line, sp) {
						nested = true // inside some other property's object
					}
				}
			}
			if !nested {
				picked = append(picked, c)
			}
		}
		if len(picked) != 1 {
			continue
		}
		edges = append(edges, model.Edge{
			SrcID: w.ep.ID, DstID: picked[0].id, Kind: model.EdgeExposes,
			Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{
				FilePath: w.ep.Path,
				Range:    model.Range{Start: model.Position{Line: w.ep.Line}},
				Source:   model.SourceSourceCode,
				Detail:   "handler bound through the route file's import",
			},
		})
	}
	return reg.AddResolvedEdges(ctx, runID, edges)
}

// followJSReexports follows a member path through files that only pass a
// name on: `module.exports = { tags }` with tags required from
// ./tags-controller moves `tags.get` to `get` in tags-controller.js.
func followJSReexports(file string, members []string, info func(string) api.JSRouters, text func(string) string, jsFiles []string) (string, []string) {
	for hop := 0; file != "" && len(members) > 0 && hop < 6; hop++ {
		r := info(file)
		local := r.Exports[members[0]]
		if local == "" && len(members) > 1 {
			// `module.exports = { get() {...}, comments }`, too large to
			// read as an export list: a member the file imports and does not
			// write as an object of its own is the imported module.
			if _, imported := r.Imports[members[0]]; imported {
				if _, own := api.JSObjectSpans([]byte(text(file)))[members[0]]; !own {
					local = members[0]
				}
			}
		}
		if local == "" {
			return file, members
		}
		imp, ok := r.Imports[local]
		if !ok {
			return file, members
		}
		next := api.ResolveJSModulePath(file, imp.Module, jsFiles)
		rest := members[1:]
		if imp.Name != "" {
			rest = append([]string{imp.Name}, rest...)
		}
		file, members = next, rest
	}
	return file, members
}
