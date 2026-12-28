package pipeline

import (
	"context"
	"path"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
)

// MountRustRouters gives each Actix, Axum and Rocket route the prefix of the
// scope, nest or mount that serves it: `web::scope("/api").service(item)`
// with `#[get("/items")] fn item` written elsewhere, `.nest("/users",
// users::router())`, `mount("/hello", routes![hello])`. It works as
// MountGoRouters does, with functions and the routers they bind as nodes.
func MountRustRouters(ctx context.Context, reg *registry.Registry, runID int64) (RouteMountStats, error) {
	return mountNativeRouters(ctx, reg, runID, ".rs",
		`content : "nest" OR content : "merge" OR content : "service" OR content : "configure" OR content : "mount"`,
		api.RustRouters)
}

// MountKtorRouters gives each route written in a `fun Route.users()` the
// prefix of the route("/api") { users() } block that calls it.
func MountKtorRouters(ctx context.Context, reg *registry.Registry, runID int64) (RouteMountStats, error) {
	return mountNativeRouters(ctx, reg, runID, ".kt", `content : "routing" OR content : "route"`, api.KtorRouters)
}

// MountVaporRouters gives the routes of a RouteCollection the prefix of the
// builder it is registered on: `app.grouped("api").register(collection: X())`.
func MountVaporRouters(ctx context.Context, reg *registry.Registry, runID int64) (RouteMountStats, error) {
	return mountNativeRouters(ctx, reg, runID, ".swift", `content : "register" OR content : "RouteCollection"`, api.VaporRouters)
}

func mountNativeRouters(ctx context.Context, reg *registry.Registry, runID int64, ext, query string, parse func([]byte) api.NativeRouters) (RouteMountStats, error) {
	var st RouteMountStats
	endpoints, err := reg.EndpointsIn(ctx, runID, ext)
	if err != nil || len(endpoints) == 0 {
		return st, err
	}
	files, err := reg.FilesMatchingIn(ctx, runID, ext, query)
	if err != nil {
		return st, err
	}
	consts := newRouteConsts(ctx, reg, runID)
	read := func(file, content string) api.NativeRouters {
		r := parse([]byte(content))
		for _, m := range r.Mounts {
			if strings.Contains(m.Prefix, api.UnreadPart) {
				return parse([]byte(consts.fill(file, content)))
			}
		}
		return r
	}
	parsed := map[string]api.NativeRouters{}
	for _, f := range files {
		parsed[f.Path] = read(f.Path, f.Content)
	}
	for _, e := range endpoints {
		if _, ok := parsed[e.Path]; ok {
			continue
		}
		content, err := reg.FileContent(ctx, runID, e.Path)
		if err != nil {
			return st, err
		}
		parsed[e.Path] = read(e.Path, content)
	}
	paths := make([]string, 0, len(parsed))
	for p := range parsed {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	byName := map[string][]mountNode{}
	for _, p := range paths {
		for name := range parsed[p].Nodes {
			byName[name] = append(byName[name], mountNode{p, name})
		}
	}

	incoming := map[mountNode][]mountEdge{}
	unsure := map[mountNode]bool{}
	named := map[mountNode]bool{} // something mounts one of its name
	unsureName := map[string]bool{}
	for _, p := range paths {
		if capability.IsTestPath(p) {
			continue // a test's own application, not where the service serves it
		}
		for _, m := range parsed[p].Mounts {
			target, cands := nativeTarget(p, m, parsed, byName)
			if target == (mountNode{}) {
				for _, c := range cands {
					named[c] = true
				}
				if m.Prefix != "" && !unsureName[m.Child] {
					unsureName[m.Child] = true
					for _, c := range cands {
						unsure[c] = true
					}
				}
				continue
			}
			parent := mountNode{p, m.Parent}
			if target != parent {
				incoming[target] = append(incoming[target], mountEdge{parent: parent, prefix: joinPrefix("", m.Prefix)})
			}
		}
	}
	mounted, bad, st := resolveMountChainsFull(incoming, st)

	renames := map[int64]string{}
	notes := newMountNotes(ctx, reg, runID)
	for _, e := range endpoints {
		route, ok := consts.route(e)
		if !ok {
			continue
		}
		raw := route.sig
		want := raw
		node := mountNode{e.Path, parsed[e.Path].Routes[e.Line]}
		if prefix, ok := mounted[node]; ok {
			want = underPrefix(raw, prefix)
		}
		note := mountNote(raw, want, bad[node] || unsure[node] && len(incoming[node]) == 0)
		if note == "" && parsed[e.Path].Unserved[e.Line] && len(incoming[node]) == 0 && !named[node] {
			note = api.UnfoundMountDoc
		}
		notes.set(e, route, note)
		if want != e.Name {
			renames[e.ID] = want
		}
	}
	st.Renamed = len(renames)
	if err := notes.write(); err != nil {
		return st, err
	}
	return st, reg.RenameEndpoints(ctx, renames)
}

// nativeTarget finds the function or router a mount names: in the module its
// path gives, in the mounting file, or, for a name brought in some way the
// file does not show (a glob import, a re-export, Kotlin's same package), the
// only one of that name. Several are returned as candidates and none chosen.
func nativeTarget(from string, m api.NativeMount, parsed map[string]api.NativeRouters, byName map[string][]mountNode) (mountNode, []mountNode) {
	if m.Module == "" && parsed[from].Nodes[m.Child] {
		return mountNode{from, m.Child}, nil
	}
	if m.Module != "" {
		best, score, tie := "", -1, false
		for _, c := range byName[m.Child] {
			if !rustModuleIs(c.file, m.Module) {
				continue
			}
			switch s := sharedDirs(from, c.file); {
			case s > score:
				best, score, tie = c.file, s, false
			case s == score:
				tie = true
			}
		}
		if best != "" && !tie {
			return mountNode{best, m.Child}, nil
		}
	}
	cands := byName[m.Child]
	if len(cands) == 1 {
		return cands[0], nil
	}
	return mountNode{}, cands
}

// rustModuleIs reports whether a file is the module a path such as
// "handlers/users" names: handlers/users.rs or handlers/users/mod.rs.
func rustModuleIs(file, module string) bool {
	stem := strings.TrimSuffix(file, ".rs")
	if path.Base(stem) == "mod" {
		stem = path.Dir(stem)
	}
	return stem == module || strings.HasSuffix(stem, "/"+module)
}
