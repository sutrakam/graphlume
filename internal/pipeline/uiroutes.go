package pipeline

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// UIRouteStats reports what BindUIRoutes settled.
type UIRouteStats struct {
	// Bound page routes got the component they show.
	Bound int
	// Renamed page routes had their path completed: a constant substituted,
	// or the prefix of the route that lazily loads their table joined on.
	Renamed int
	// Layouts is the number of layout links written.
	Layouts int
}

var (
	nextPageBase    = regexp.MustCompile(`^page\.(?:ts|tsx|js|jsx|mjs)$`)
	svelteRouteBase = regexp.MustCompile(`^\+page(?:\.server)?\.(?:ts|js|svelte)$`)
	uiPlaceholder   = regexp.MustCompile(`\$\{([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)+)\}`)
)

// uiCtx holds what the pass reads more than once.
type uiCtx struct {
	ctx    context.Context
	reg    *registry.Registry
	runID  int64
	files  map[string]bool
	byStem map[string][]string
	text   map[string]string
	imps   map[string]map[string]api.UIImport
	defs   map[string]*registry.FileDefinitions
}

// BindUIRoutes finishes the client-side page routes (api.UIRouteMethod) once
// the whole run is known: it binds each route to the component it shows
// (through the route file's imports, or the default export of a lazily
// imported file), completes a path read from a constant object or nested
// under a lazily loaded child table, and links a Next.js or SvelteKit page to
// the layout files that wrap it. Nothing here is compiler-proven: a route
// keeps the confidence its declaration earned, and a name or path the pass
// cannot settle is left as written rather than guessed.
func BindUIRoutes(ctx context.Context, reg *registry.Registry, runID int64) (UIRouteStats, error) {
	var st UIRouteStats
	eps, err := reg.UIRouteEndpoints(ctx, runID)
	if err != nil || len(eps) == 0 {
		return st, err
	}
	files, err := reg.Files(ctx, runID)
	if err != nil {
		return st, fmt.Errorf("ui routes: files: %w", err)
	}
	u := &uiCtx{ctx: ctx, reg: reg, runID: runID, files: map[string]bool{}, byStem: map[string][]string{},
		text: map[string]string{}, imps: map[string]map[string]api.UIImport{}, defs: map[string]*registry.FileDefinitions{}}
	for _, f := range files {
		u.files[f.Path] = true
		stem := scriptStem(f.Path)
		u.byStem[stem] = append(u.byStem[stem], f.Path)
	}

	// Paths: constants substituted, and the prefix of the route whose
	// loadChildren names this file joined on.
	own := map[int64]string{}
	mountOf := map[string][]int{} // file -> indexes of the routes that lazily load it
	for i, e := range eps {
		sig, ok := analyze.EndpointSignature(e.FQN, e.Path)
		if !ok {
			sig = e.Name
		}
		own[e.ID] = u.substitute(e.Path, strings.TrimPrefix(sig, api.UIRouteMethod+" "))
		if stem, ok := strings.CutPrefix(e.Handler, api.UIChildrenPrefix); ok {
			for _, f := range u.resolveStem(e.Path, stem) {
				mountOf[f] = append(mountOf[f], i)
			}
		}
	}
	full := map[int64]string{}
	var fullPath func(i, depth int) string
	fullPath = func(i, depth int) string {
		e := eps[i]
		if p, ok := full[e.ID]; ok {
			return p
		}
		p := own[e.ID]
		if ms := mountOf[e.Path]; len(ms) == 1 && depth < 8 && ms[0] != i {
			// A lazily loaded table's paths are relative to the route that
			// loads it (Angular refuses a leading slash there); the extractor
			// wrote them rooted, so the root is dropped before joining.
			p = joinUIPath(fullPath(ms[0], depth+1), strings.TrimPrefix(p, "/"))
		}
		full[e.ID] = p
		return p
	}
	renames := map[int64]string{}
	for i, e := range eps {
		if name := api.UIRouteMethod + " " + fullPath(i, 0); name != e.Name {
			renames[e.ID] = name
		}
	}
	if err := reg.RenameEndpoints(ctx, renames); err != nil {
		return st, err
	}
	st.Renamed = len(renames)

	var edges []model.Edge
	edge := func(e registry.UIRouteEndpoint, dst int64, conf model.Confidence, detail string) {
		if conf == "" || conf == model.ConfidenceExact {
			conf = model.ConfidenceMedium
		}
		edges = append(edges, model.Edge{
			SrcID: e.ID, DstID: dst, Kind: model.EdgeExposes, Confidence: conf,
			Evidence: model.Evidence{
				FilePath: e.Path,
				Range:    model.Range{Start: model.Position{Line: e.Line}},
				Source:   model.SourceSourceCode,
				Detail:   detail,
			},
		})
	}
	for _, e := range eps {
		if !e.Bound && e.Handler != "" && !strings.HasPrefix(e.Handler, api.UIChildrenPrefix) {
			if id := u.target(e); id != 0 {
				edge(e, id, e.Confidence, "ui route component")
				st.Bound++
			}
		}
		for _, id := range u.layouts(e.Path) {
			edge(e, id, model.ConfidenceHigh, registry.UILayoutDetail)
			st.Layouts++
		}
	}
	if _, err := reg.AddResolvedEdges(ctx, runID, edges); err != nil {
		return st, fmt.Errorf("ui routes: write edges: %w", err)
	}
	return st, nil
}

// scriptStem is a path without its source extension.
func scriptStem(p string) string {
	ext := path.Ext(p)
	switch ext {
	case ".vue", ".svelte", ".tsx", ".jsx", ".ts", ".js", ".mjs", ".cjs", ".mts", ".cts":
		return strings.TrimSuffix(p, ext)
	}
	return p
}

// joinUIPath joins a parent route's path and a child's, as api.JoinUIPath.
func joinUIPath(parent, child string) string { return api.JoinUIPath(parent, child) }

func (u *uiCtx) content(p string) string {
	if t, ok := u.text[p]; ok {
		return t
	}
	t, err := u.reg.FileContent(u.ctx, u.runID, p)
	if err != nil {
		t = ""
	}
	u.text[p] = t
	return t
}

func (u *uiCtx) imports(p string) map[string]api.UIImport {
	if m, ok := u.imps[p]; ok {
		return m
	}
	m := api.UIImports(u.content(p))
	u.imps[p] = m
	return m
}

// resolveStem returns the files a module path names, seen from file: an
// exact stem or its index file; an alias (`@/x`, `~/x`) by suffix, the
// candidate nearest the importing file winning, none when that is a tie.
func (u *uiCtx) resolveStem(from, stem string) []string {
	stem = scriptStem(stem)
	if strings.HasPrefix(stem, ".") {
		stem = path.Join(path.Dir(from), stem)
	}
	for _, s := range []string{stem, stem + "/index"} {
		if ps := u.byStem[s]; len(ps) > 0 {
			return ps
		}
	}
	rest := stem
	for _, a := range []string{"@/", "~/", "#/", "$lib/"} {
		if r, ok := strings.CutPrefix(stem, a); ok {
			rest = r
			if a == "$lib/" {
				rest = "lib/" + r
			}
			break
		}
	}
	if rest == stem && !strings.HasPrefix(stem, "@") {
		return nil
	}
	var best []string
	bestScore := -1
	for s, ps := range u.byStem {
		if !strings.HasSuffix(s, "/"+rest) && !strings.HasSuffix(s, "/"+rest+"/index") {
			continue
		}
		score := commonDirPrefix(from, s)
		switch {
		case score > bestScore:
			best, bestScore = ps, score
		case score == bestScore:
			best = nil
		}
	}
	return best
}

func commonDirPrefix(a, b string) int {
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	n := 0
	for n < len(as)-1 && n < len(bs)-1 && as[n] == bs[n] {
		n++
	}
	return n
}

// substitute replaces each ${obj.key...} in a route path with the string the
// constant object holds there, read from the route file or the file it
// imports obj from. A placeholder it cannot read stays as written.
func (u *uiCtx) substitute(from, p string) string {
	if !strings.Contains(p, "${") {
		return p
	}
	out := uiPlaceholder.ReplaceAllStringFunc(p, func(ph string) string {
		chain := strings.Split(ph[2:len(ph)-1], ".")
		if v, ok := api.ConstMember(u.content(from), chain[0], chain[1:]); ok {
			return v
		}
		imp, ok := u.imports(from)[chain[0]]
		if !ok || imp.Name == "*" {
			return ph
		}
		name := imp.Name
		if imp.Default {
			name = api.DefaultExportName(u.content(from))
		}
		for _, f := range u.resolveStem(from, imp.Spec) {
			if v, ok := api.ConstMember(u.content(f), name, chain[1:]); ok {
				return v
			}
		}
		return ph
	})
	if strings.Contains(out, "${") {
		return out
	}
	return api.JoinUIPath(out)
}

func (u *uiCtx) definitions(p string) *registry.FileDefinitions {
	if d, ok := u.defs[p]; ok {
		return d
	}
	m, err := u.reg.DefinitionsInFiles(u.ctx, u.runID, []string{p})
	var d *registry.FileDefinitions
	if err == nil {
		d = m[p]
	}
	u.defs[p] = d
	return d
}

// target finds the component a page route shows.
func (u *uiCtx) target(e registry.UIRouteEndpoint) int64 {
	if stem, ok := strings.CutPrefix(e.Handler, api.UIImportPrefix); ok {
		if fs := u.resolveStem(e.Path, stem); len(fs) == 1 {
			return u.component(fs[0], "")
		}
		return 0
	}
	imp, ok := u.imports(e.Path)[e.Handler]
	if !ok || imp.Name == "*" {
		return 0
	}
	fs := u.resolveStem(e.Path, imp.Spec)
	if len(fs) != 1 {
		return 0
	}
	if imp.Default {
		return u.component(fs[0], "")
	}
	return u.component(fs[0], imp.Name)
}

// component is the symbol a file offers under name, or its default export
// when name is empty: the default-exported definition, a single-file
// component's own class, else the file itself.
func (u *uiCtx) component(file, name string) int64 {
	d := u.definitions(file)
	if name == "" {
		name = api.DefaultExportName(u.content(file))
	}
	if name == "" && (strings.HasSuffix(file, ".vue") || strings.HasSuffix(file, ".svelte")) {
		name = strings.TrimSuffix(path.Base(file), path.Ext(file))
	}
	if d != nil && name != "" {
		var best *model.Symbol
		for i := range d.Symbols {
			s := &d.Symbols[i]
			if s.Name != name {
				continue
			}
			switch s.Kind {
			case model.KindClass, model.KindFunction, model.KindVariable, model.KindConstant:
				if best == nil || s.Range.Start.Line < best.Range.Start.Line {
					best = s
				}
			}
		}
		if best != nil {
			return best.ID
		}
	}
	ids, err := u.reg.FileSymbolIDs(u.ctx, u.runID, []string{file})
	if err != nil {
		return 0
	}
	return ids[file]
}

// layouts returns the layout components that wrap the page a route file
// belongs to: Next.js layout files from the app router's root down to the
// page's directory, SvelteKit +layout.svelte files from src/routes down.
func (u *uiCtx) layouts(file string) []int64 {
	dirs := strings.Split(path.Dir(file), "/")
	base := path.Base(file)
	var names []string
	root := -1
	switch {
	case nextPageBase.MatchString(base):
		for i, d := range dirs {
			if d == "app" {
				root = i
				break
			}
		}
		names = []string{"layout.tsx", "layout.jsx", "layout.ts", "layout.js"}
	case svelteRouteBase.MatchString(base):
		for i := len(dirs) - 1; i >= 0; i-- {
			if dirs[i] == "routes" && (i == 0 || dirs[i-1] == "src") {
				root = i
				break
			}
		}
		names = []string{"+layout.svelte"}
	}
	if root < 0 {
		return nil
	}
	var out []int64
	for i := root; i < len(dirs); i++ {
		dir := strings.Join(dirs[:i+1], "/")
		for _, n := range names {
			lf := dir + "/" + n
			if !u.files[lf] {
				continue
			}
			if id := u.component(lf, ""); id != 0 {
				out = append(out, id)
			}
			break
		}
	}
	return out
}
