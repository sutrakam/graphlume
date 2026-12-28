package pipeline

import (
	"context"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
)

// nestPrefixes is what a NestJS application puts before its controllers'
// routes beside the global prefix: the version of a route under URI
// versioning, and the path RouterModule gives the controller's module.
type nestPrefixes struct {
	files    map[string]api.NestFile // of each file that declares endpoints
	version  *api.NestVersioning     // nil when versions are not in the URL
	several  bool                    // more than one application, versioned apart
	byClass  map[string]string       // controller -> its module's path
	badClass map[string]bool         // controllers of a module with two paths
}

// nestModulePrefixes reads the applications' versioning and router modules.
func nestModulePrefixes(ctx context.Context, reg *registry.Registry, runID int64, endpoints []registry.EndpointRow) (nestPrefixes, error) {
	out := nestPrefixes{files: map[string]api.NestFile{}, byClass: map[string]string{}, badClass: map[string]bool{}}
	files, err := reg.JSFilesMatching(ctx, runID, `content : "enableversioning" OR content : "routermodule"`)
	if err != nil || len(files) == 0 {
		return out, err
	}
	paths := map[string]string{} // module -> path
	bad := map[string]bool{}
	routed := false
	for _, f := range files {
		if capability.IsTestPath(f.Path) {
			continue
		}
		if v, ok := api.NestURIVersioning([]byte(f.Content)); ok {
			if out.version != nil && *out.version != v {
				out.several = true
			}
			out.version = &v
		}
		for module, p := range api.NestRouterModules([]byte(f.Content)) {
			routed = true
			if old, seen := paths[module]; seen && old != p {
				bad[module] = true
			}
			paths[module] = p
		}
	}
	if routed {
		modules, err := reg.JSFilesMatching(ctx, runID, `content : "controllers" AND content : "module"`)
		if err != nil {
			return out, err
		}
		for _, f := range modules {
			if capability.IsTestPath(f.Path) {
				continue
			}
			for module, controllers := range api.NestModuleControllers([]byte(f.Content)) {
				p, ok := paths[module]
				if !ok {
					continue
				}
				for _, c := range controllers {
					if old, seen := out.byClass[c]; seen && old != p || bad[module] {
						out.badClass[c] = true
					}
					out.byClass[c] = p
				}
			}
		}
	}
	if out.version == nil && len(out.byClass) == 0 {
		return out, nil
	}
	for _, e := range endpoints {
		if _, done := out.files[e.Path]; done {
			continue
		}
		content, err := reg.FileContent(ctx, runID, e.Path)
		if err != nil || !strings.Contains(content, "@Controller") {
			out.files[e.Path] = api.NestFile{}
			continue
		}
		out.files[e.Path] = api.ReadNestFile([]byte(content))
	}
	return out, nil
}

// prefix is the version and module path before an endpoint's route.
func (n nestPrefixes) prefix(e registry.EndpointRow) string {
	at, ok := n.files[e.Path][e.Line]
	if !ok || n.unsure(e) {
		return ""
	}
	prefix := n.byClass[at.Class]
	if n.version != nil {
		if v := n.version.Of(at.Versions); v != "" {
			prefix = api.JoinRoutePath(v, prefix)
		}
	}
	return prefix
}

// unsure reports whether an endpoint is served under more than one of them.
func (n nestPrefixes) unsure(e registry.EndpointRow) bool {
	at, ok := n.files[e.Path][e.Line]
	return ok && (n.badClass[at.Class] || n.version != nil && (n.several || n.version.Several(at.Versions)))
}
