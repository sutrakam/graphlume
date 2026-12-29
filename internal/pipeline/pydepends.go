package pipeline

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// PyDependsStats is what the FastAPI dependency pass did.
type PyDependsStats struct {
	// Sites is how many Depends(...) and Security(...) the run's files hold.
	Sites int
	// Unresolved is how many of them name something the pass could not
	// follow to one definition in the repository: a callable built at run
	// time, a name from an installed package, an instance whose class has no
	// __call__ the source shows.
	Unresolved int
	// Functions is how many edges link a function to a dependency its
	// parameters ask for; Routes how many link a route to one declared on
	// the route, its router, an include_router above it, or the app.
	Functions int
	Routes    int
}

// pyDepTarget is a resolved dependency: the definition FastAPI calls.
type pyDepTarget struct {
	id int64
	// class is set when the dependency is a class, which FastAPI constructs.
	class bool
	// via says how an instance was followed to its __call__, "" otherwise.
	via string
}

// pyRouterDep is a dependency declared for a whole router.
type pyRouterDep struct {
	target pyDepTarget
	name   string
	file   string
	line   int
	where  string
}

// LinkPythonDependencies links FastAPI dependencies to what they run for.
//
// A dependency is never called by the code that needs it: the request is
// `Depends(x)` in a parameter list, on a route, on a router, on an
// include_router or on the app, and the framework makes the call. With no
// call site there was no edge, so "what runs before this route" and "who
// depends on get_db" had no answer, and a dependency declared on a router in
// one file was invisible from the routes another file declares on it.
//
// Two kinds of edge are written, both `high` (the binding is read from the
// source text through the file's own imports; nothing here is compiler-proven,
// so never exact):
//
//   - function CALLS dependency, for a Depends in the function's parameters,
//     directly or through an `Annotated[..., Depends(x)]` alias. A dependency
//     that is a class is INSTANTIATES instead.
//   - route EXPOSES dependency, for a Depends on the route's decorator, on the
//     router it is declared on (APIRouter(dependencies=) or
//     FastAPI(dependencies=)), or on any include_router that mounts that
//     router, however far up. The detail starts with
//     registry.DependencyDetail, which is what tells a guard from the handler.
//
// A dependency that is an instance of a class is linked to that class's
// `__call__`, its own or the nearest inherited one, because that is the code
// that runs.
//
// The pass replaces its own edges every time it runs, so a dependency removed
// from a router stops being linked to that router's routes.
func LinkPythonDependencies(ctx context.Context, reg *registry.Registry, runID int64) (PyDependsStats, error) {
	var st PyDependsStats
	files, err := reg.PythonFilesMatching(ctx, runID, `content : "Depends" OR content : "Security"`)
	if err != nil {
		return st, err
	}
	l := &pyDepLinker{ctx: ctx, reg: reg, runID: runID, src: newPySources(ctx, reg, runID),
		parsed: map[string]api.PyDepends{}, defs: map[string]map[string]registry.PyDefinition{}}
	var depFiles []string
	for _, f := range files {
		l.src.put(f.Path, f.Content)
		if d := l.depends(f.Path); len(d.Deps) > 0 {
			depFiles = append(depFiles, f.Path)
			st.Sites += len(d.Deps)
		}
	}
	if len(depFiles) == 0 {
		// Nothing asks for a dependency now; whatever an earlier pass linked
		// is gone with it.
		_, err := reg.ReplaceDependencyEdges(ctx, runID, nil)
		return st, err
	}
	paths, err := reg.FilePaths(ctx, runID)
	if err != nil {
		return st, err
	}
	for _, p := range paths {
		if strings.HasSuffix(p, ".py") {
			l.pyFiles = append(l.pyFiles, p)
		}
	}
	sort.Strings(l.pyFiles)
	l.modules = newPyModules(l.pyFiles)

	var edges []model.Edge
	seen := map[[5]any]bool{}
	add := func(e model.Edge) bool {
		k := [5]any{e.SrcID, e.DstID, e.Kind, e.Evidence.FilePath, e.Evidence.Range.Start.Line}
		if e.SrcID == e.DstID || seen[k] {
			return false
		}
		seen[k] = true
		edges = append(edges, e)
		return true
	}
	edge := func(src int64, t pyDepTarget, kind model.EdgeKind, file string, line int, what string) model.Edge {
		detail := registry.DependencyDetail + ": " + what
		if t.via != "" {
			detail += ", " + t.via
		}
		return model.Edge{
			SrcID: src, DstID: t.id, Kind: kind, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{
				FilePath: file, Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: detail,
			},
		}
	}
	callKind := func(t pyDepTarget) model.EdgeKind {
		if t.class {
			return model.EdgeInstantiates
		}
		return model.EdgeCalls
	}

	endpoints, err := reg.PythonEndpoints(ctx, runID)
	if err != nil {
		return st, err
	}
	type at struct {
		file string
		line int
	}
	endpointsAt := map[at][]int64{}
	for _, e := range endpoints {
		if analyze.IsDerivedEndpointFQN(e.FQN) {
			continue
		}
		endpointsAt[at{e.Path, e.Line}] = append(endpointsAt[at{e.Path, e.Line}], e.ID)
	}

	// Dependencies declared for a whole router, by the router they are
	// declared on, and for a mount, by the include_router call.
	own := map[mountNode][]pyRouterDep{}
	onMount := map[at][]pyRouterDep{}
	for _, file := range depFiles {
		d := l.depends(file)
		for _, dep := range d.Deps {
			t, ok := l.target(file, dep.Name)
			if !ok {
				st.Unresolved++
				continue
			}
			written := "Depends(" + dep.Name + ")"
			switch dep.Place {
			case api.PyDepParam:
				if fn, ok := l.function(file, dep.Owner, dep.OwnerLine); ok {
					if add(edge(fn, t, callKind(t), file, dep.Line, written+" in the parameters of "+dep.Owner)) {
						st.Functions++
					}
				}
			case api.PyDepRoute:
				for _, id := range endpointsAt[at{file, dep.OwnerLine}] {
					if add(edge(id, t, model.EdgeExposes, file, dep.Line, written+" on the route")) {
						st.Routes++
					}
				}
			case api.PyDepRouter:
				n := mountNode{file, dep.Owner}
				own[n] = append(own[n], pyRouterDep{t, dep.Name, file, dep.Line, written + " on " + dep.Owner})
			case api.PyDepMount:
				k := at{file, dep.OwnerLine}
				onMount[k] = append(onMount[k], pyRouterDep{t, dep.Name, file, dep.Line, written + " on include_router"})
			}
		}
	}

	// A parameter typed with an alias asks for what the alias carries.
	for _, file := range depFiles {
		for _, a := range l.depends(file).Annotations {
			aliasFile, alias, ok := l.locate(file, a.Name, 0)
			if !ok {
				continue
			}
			for _, dep := range l.depends(aliasFile).Deps {
				if dep.Place != api.PyDepAlias || dep.Owner != alias {
					continue
				}
				t, ok := l.target(aliasFile, dep.Name)
				if !ok {
					continue // counted where the alias is declared
				}
				if fn, ok := l.function(file, a.Func, a.FuncLine); ok {
					if add(edge(fn, t, callKind(t), file, a.Line,
						"Depends("+dep.Name+") through "+alias+" in the parameters of "+a.Func)) {
						st.Functions++
					}
				}
			}
		}
	}
	// An alias may be used by a file that writes no Depends of its own.
	if err := l.aliasUsers(depFiles, func(file string, a api.PyAnnotation, aliasFile, alias string) {
		for _, dep := range l.depends(aliasFile).Deps {
			if dep.Place != api.PyDepAlias || dep.Owner != alias {
				continue
			}
			t, ok := l.target(aliasFile, dep.Name)
			if !ok {
				continue
			}
			if fn, ok := l.function(file, a.Func, a.FuncLine); ok {
				if add(edge(fn, t, callKind(t), file, a.Line,
					"Depends("+dep.Name+") through "+alias+" in the parameters of "+a.Func)) {
					st.Functions++
				}
			}
		}
	}); err != nil {
		return st, err
	}

	// Router-level dependencies reach every route of the router, and of every
	// router mounted beneath it.
	if len(own) > 0 || len(onMount) > 0 {
		mountFiles, err := reg.PythonMountFiles(ctx, runID)
		if err != nil {
			return st, err
		}
		type mountAbove struct {
			parent mountNode
			deps   []pyRouterDep
		}
		above := map[mountNode][]mountAbove{}
		for _, f := range mountFiles {
			l.src.put(f.Path, f.Content)
			info := l.src.routers(f.Path)
			for _, m := range info.Mounts {
				if m.Module != "" || m.Child == "" {
					continue // a Django include(): no FastAPI dependencies there
				}
				child := mountNode{f.Path, m.Child}
				if mod, variable, ok := info.ResolveMountTarget(m.Child); ok {
					target, _ := l.modules.resolve(f.Path, mod)
					if target == "" {
						continue
					}
					child = mountNode{target, variable}
				} else if strings.Contains(m.Child, ".") {
					continue
				}
				// A test that builds its own app around the service's router
				// says nothing about how the service serves it.
				if capability.IsTestPath(f.Path) && !capability.IsTestPath(child.file) {
					continue
				}
				above[child] = append(above[child], mountAbove{mountNode{f.Path, m.Parent}, onMount[at{f.Path, m.Line}]})
			}
		}
		memo := map[mountNode][]pyRouterDep{}
		visiting := map[mountNode]bool{}
		var inherited func(n mountNode) []pyRouterDep
		inherited = func(n mountNode) []pyRouterDep {
			if got, ok := memo[n]; ok {
				return got
			}
			if visiting[n] {
				return nil // a mount cycle adds nothing
			}
			visiting[n] = true
			out := append([]pyRouterDep(nil), own[n]...)
			for _, m := range above[n] {
				out = append(out, m.deps...)
				out = append(out, inherited(m.parent)...)
			}
			delete(visiting, n)
			memo[n] = out
			return out
		}
		receivers := map[string]map[int]string{}
		for _, e := range endpoints {
			if analyze.IsDerivedEndpointFQN(e.FQN) {
				continue
			}
			recv, ok := receivers[e.Path]
			if !ok {
				recv = l.src.routers(e.Path).Receivers
				receivers[e.Path] = recv
			}
			name, ok := recv[e.Line]
			if !ok {
				continue
			}
			for _, dep := range inherited(mountNode{e.Path, name}) {
				if add(edge(e.ID, dep.target, model.EdgeExposes, dep.file, dep.line, dep.where)) {
					st.Routes++
				}
			}
		}
	}

	_, err = reg.ReplaceDependencyEdges(ctx, runID, edges)
	return st, err
}

type pyDepLinker struct {
	ctx     context.Context
	reg     *registry.Registry
	runID   int64
	src     *pySources
	pyFiles []string
	modules pyModules
	parsed  map[string]api.PyDepends
	defs    map[string]map[string]registry.PyDefinition
}

func (l *pyDepLinker) depends(file string) api.PyDepends {
	if d, ok := l.parsed[file]; ok {
		return d
	}
	t, _ := l.src.content(file)
	d := api.PythonDepends([]byte(t))
	l.parsed[file] = d
	return d
}

func (l *pyDepLinker) definitions(file string) map[string]registry.PyDefinition {
	if d, ok := l.defs[file]; ok {
		return d
	}
	d, err := l.reg.PythonFileDefinitions(l.ctx, l.runID, file)
	if err != nil {
		d = nil
	}
	l.defs[file] = d
	return d
}

// function is the def named name that starts on line of file.
func (l *pyDepLinker) function(file, name string, line int) (int64, bool) {
	for full, d := range l.definitions(file) {
		if d.StartLine != line || d.Kind != model.KindFunction && d.Kind != model.KindMethod {
			continue
		}
		if full == name || strings.HasSuffix(full, "."+name) {
			return d.ID, true
		}
	}
	return 0, false
}

// locate follows a name written in file to the file that defines it and its
// name there, through imports and the re-exports of packages. ok is false
// for a name neither defined in file nor explained by its imports, and for
// one whose module is not a file of the repository.
func (l *pyDepLinker) locate(file, expr string, depth int) (string, string, bool) {
	if depth > 8 {
		return "", "", false
	}
	if _, ok := l.definitions(file)[expr]; ok {
		return file, expr, true
	}
	mod, name, ok := api.PyRouters{Imports: l.depends(file).Imports}.ResolveMountTarget(expr)
	if !ok {
		return "", "", false
	}
	target, _ := l.modules.resolve(file, mod)
	if target == "" || target == file {
		return "", "", false
	}
	return l.locate(target, name, depth+1)
}

// target resolves a dependency written in file to what FastAPI calls.
func (l *pyDepLinker) target(file, expr string) (pyDepTarget, bool) {
	defFile, name, ok := l.locate(file, expr, 0)
	if !ok {
		return pyDepTarget{}, false
	}
	d := l.definitions(defFile)[name]
	switch d.Kind {
	case model.KindFunction, model.KindMethod:
		return pyDepTarget{id: d.ID}, true
	case model.KindClass:
		return pyDepTarget{id: d.ID, class: true}, true
	case model.KindConstant, model.KindVariable:
		// An instance: what runs is its class's __call__.
		built, ok := l.depends(defFile).Instances[name]
		if !ok {
			return pyDepTarget{}, false
		}
		classFile, class, ok := l.locate(defFile, built, 0)
		if !ok || l.definitions(classFile)[class].Kind != model.KindClass {
			return pyDepTarget{}, false
		}
		id, owner, ok := l.callMethod(classFile, class, 0)
		if !ok {
			return pyDepTarget{}, false
		}
		via := "an instance of " + class + ", called through " + owner + ".__call__"
		return pyDepTarget{id: id, via: via}, true
	}
	return pyDepTarget{}, false
}

// callMethod finds the __call__ an instance of class runs: the class's own,
// else the first one its bases give, left to right and depth first.
func (l *pyDepLinker) callMethod(file, class string, depth int) (int64, string, bool) {
	if depth > 8 {
		return 0, "", false
	}
	if d, ok := l.definitions(file)[class+".__call__"]; ok {
		return d.ID, class, true
	}
	for _, base := range l.depends(file).Bases[class] {
		baseFile, baseName, ok := l.locate(file, base, 0)
		if !ok || baseFile == file && baseName == class {
			continue
		}
		if id, owner, ok := l.callMethod(baseFile, baseName, depth+1); ok {
			return id, owner, true
		}
	}
	return 0, "", false
}

// aliasUsers calls use for each parameter, in a file that writes no Depends
// itself, that is typed with an alias one of depFiles declares.
func (l *pyDepLinker) aliasUsers(depFiles []string, use func(file string, a api.PyAnnotation, aliasFile, alias string)) error {
	aliases := map[string]bool{}
	isDepFile := map[string]bool{}
	for _, f := range depFiles {
		isDepFile[f] = true
		for _, dep := range l.depends(f).Deps {
			if dep.Place == api.PyDepAlias {
				aliases[dep.Owner] = true
			}
		}
	}
	names := make([]string, 0, len(aliases))
	for a := range aliases {
		names = append(names, a)
	}
	sort.Strings(names)
	done := map[string]bool{}
	// Many aliases to a query: the files that use one mostly use others, and a
	// query for each read the same text once per alias.
	const perQuery = 100
	for part := range slices.Chunk(names, perQuery) {
		terms := make([]string, len(part))
		for i, alias := range part {
			terms[i] = `content : "` + strings.ReplaceAll(alias, `"`, ``) + `"`
		}
		users, err := l.reg.PythonFilesMatching(l.ctx, l.runID, strings.Join(terms, " OR "))
		if err != nil {
			return err
		}
		for _, f := range users {
			if isDepFile[f.Path] || done[f.Path] {
				continue
			}
			done[f.Path] = true
			l.src.put(f.Path, f.Content)
			for _, a := range l.depends(f.Path).Annotations {
				if aliasFile, name, ok := l.locate(f.Path, a.Name, 0); ok {
					use(f.Path, a, aliasFile, name)
				}
			}
		}
	}
	return nil
}
