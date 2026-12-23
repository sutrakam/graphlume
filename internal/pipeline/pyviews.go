package pipeline

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Django views and DRF viewsets declared in another file than the urlconf.
//
// `router.register(r"articles", ArticleViewSet)` serves the actions the
// viewset's class has, and `path("login/", LoginAPIView.as_view())` runs the
// view's verb methods; the class is nearly always imported from views.py.
// Extract reads the urlconf alone, so it reports no viewset routes it cannot
// read and binds no handler for a view class. This pass follows the
// urlconf's imports to the class, and the class's to its bases.
//
// A viewset whose class or one of whose bases cannot be read serves routes
// nobody can name, so none is reported; the count says how many. The routes
// of a resolved viewset are derived endpoints placed on the register call,
// medium: the router's naming rule gives them, not a literal.

// pyClasses reads the classes of a Python file once per pass.
func (s *pySources) pyClasses(file string) map[string]api.PyClass {
	if c, ok := s.classes[file]; ok {
		return c
	}
	t, _ := s.content(file)
	c := api.PyClasses([]byte(t))
	for name, k := range c {
		k.File = file
		c[name] = k
	}
	s.classes[file] = c
	return c
}

// pyClassFinder finds a class by the name file writes it as: one the file
// declares, else the one its imports name, following re-exports.
func pyClassFinder(file string, src *pySources, pyFiles []string) api.PyClassFinder {
	return func(name string) (api.PyClass, api.PyClassFinder, bool) {
		info := src.routers(file)
		if !strings.Contains(name, ".") {
			if c, ok := src.pyClasses(file)[name]; ok {
				if _, imported := info.Imports[name]; !imported {
					return c, pyClassFinder(file, src, pyFiles), true
				}
			}
		}
		mod, cname, ok := info.ResolveMountTarget(name)
		if !ok {
			return api.PyClass{}, nil, false
		}
		from := file
		for hop := 0; hop < 4; hop++ {
			target, _ := resolvePyModule(from, mod, pyFiles)
			if target == "" || target == from {
				return api.PyClass{}, nil, false
			}
			if c, ok := src.pyClasses(target)[cname]; ok {
				return c, pyClassFinder(target, src, pyFiles), true
			}
			imp, ok := src.routers(target).Imports[cname]
			if !ok || imp.Name == "" {
				return api.PyClass{}, nil, false
			}
			from, mod, cname = target, imp.Module, imp.Name
		}
		return api.PyClass{}, nil, false
	}
}

// pyViewStats is what the view pass did.
type pyViewStats struct {
	ViewSets, Unresolved, ViewsBound int
}

// pythonViewSetEndpoints derives the routes of each DRF viewset a urlconf
// registers from another file.
func pythonViewSetEndpoints(pyFiles []string, src *pySources, mounted map[mountNode]string, bad map[mountNode]bool, st *pyViewStats) []registry.DerivedEndpoint {
	var out []registry.DerivedEndpoint
	for _, file := range pyFiles {
		if !api.IsDjangoURLConf(file) || capability.IsTestPath(file) {
			continue
		}
		text, ok := src.content(file)
		if !ok || !strings.Contains(text, ".register(") {
			continue
		}
		regs := api.DRFRegistrations(file, []byte(text))
		if len(regs) == 0 {
			continue
		}
		node := mountNode{file, api.DjangoURLPatterns}
		if bad[node] {
			st.Unresolved += len(regs)
			continue // served under two prefixes: no one path to name
		}
		prefix := mounted[node]
		find := pyClassFinder(file, src, pyFiles)
		for _, r := range regs {
			if api.DRFResolvedInFile([]byte(text), r) {
				continue // the file's own routes
			}
			c, cf, ok := find(r.Class)
			if !ok {
				st.Unresolved++
				continue
			}
			spec, ok := api.ResolveDRFViewSet(c, cf)
			if !ok {
				st.Unresolved++
				continue
			}
			st.ViewSets++
			for _, rt := range api.DRFRoutes(r, spec, model.ConfidenceMedium) {
				sig := rt.Method + " " + api.JoinRoutePath(prefix, rt.Path)
				out = append(out, registry.DerivedEndpoint{
					Path: file, Line: rt.Line, Name: sig,
					FQN:        analyze.DerivedEndpointFQN(file, sig, fmt.Sprintf("%s:%d", c.File, c.Line)),
					Handler:    rt.Handler,
					Confidence: model.ConfidenceMedium,
				})
			}
		}
	}
	return out
}

// bindPythonViewClasses links each route whose handler is a view class (a
// Django `View.as_view()`, a Flask MethodView) to the methods a request to it
// runs, or to the class when the class inherits every one of them.
func bindPythonViewClasses(ctx context.Context, reg *registry.Registry, runID int64,
	endpoints []registry.EndpointRow, pyFiles []string, src *pySources, st *pyViewStats,
) error {
	type want struct {
		ep   registry.EndpointRow
		fqns []string
	}
	var wants []want
	files := map[string]bool{}
	for _, e := range endpoints {
		if analyze.IsDerivedEndpointFQN(e.FQN) || capability.IsTestPath(e.Path) || e.Handler == "" {
			continue
		}
		if method, _, _ := strings.Cut(e.Name, " "); method != "ANY" {
			continue
		}
		if _, ok := src.content(e.Path); !ok {
			continue
		}
		c, cf, ok := pyClassFinder(e.Path, src, pyFiles)(e.Handler)
		if !ok {
			continue
		}
		w := want{ep: e}
		for _, m := range api.PyViewHandlers(c, cf) {
			w.fqns = append(w.fqns, m.File+":"+m.Class+"."+m.Method)
			files[m.File] = true
		}
		if len(w.fqns) == 0 {
			w.fqns = []string{c.File + ":" + c.Name}
			files[c.File] = true
		}
		wants = append(wants, w)
	}
	if len(wants) == 0 {
		return nil
	}
	paths := make([]string, 0, len(files))
	for f := range files {
		paths = append(paths, f)
	}
	syms, _, err := reg.SymbolsOfFiles(ctx, runID, paths)
	if err != nil {
		return err
	}
	byFQN := map[string]int64{}
	for _, s := range syms {
		byFQN[s.FQN] = s.ID
	}
	var edges []model.Edge
	for _, w := range wants {
		bound := false
		for _, f := range w.fqns {
			id, ok := byFQN[f]
			if !ok {
				continue
			}
			bound = true
			edges = append(edges, model.Edge{
				SrcID: w.ep.ID, DstID: id, Kind: model.EdgeExposes,
				Confidence: model.ConfidenceMedium,
				Evidence: model.Evidence{
					FilePath: w.ep.Path,
					Range:    model.Range{Start: model.Position{Line: w.ep.Line}},
					Source:   model.SourceSourceCode,
					Detail:   "view class method bound through the urlconf's import",
				},
			})
		}
		if bound {
			st.ViewsBound++
		}
	}
	_, err = reg.AddResolvedEdges(ctx, runID, edges)
	return err
}
