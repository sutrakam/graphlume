package api

import (
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

// # PHP routes mounted under a prefix another file chooses
//
// Laravel loads routes/api.php from a service provider,
// `Route::prefix('api')->middleware('api')->group(base_path('routes/api.php'))`,
// or from bootstrap/app.php, `->withRouting(api: __DIR__.'/../routes/api.php')`,
// which serves it under /api unless `apiPrefix:` says otherwise. Symfony
// imports a directory of attribute-routed controllers from
// config/routes.yaml with `resource:` and `prefix:`. Extract reads one file at
// a time, so the routes of routes/api.php were /tags, not /api/tags. What a
// mounting file says is read here; a pass that sees the whole run renames the
// endpoints.

// PHPRouteMount is one prefix a file applies to the routes of another file
// (Laravel) or of every file under a directory (Symfony).
type PHPRouteMount struct {
	// Target is the repository path of the routes file, or of the directory
	// when Dir is true.
	Target string
	Dir    bool
	Prefix string
	Line   int
	// Literal is true when the mount names the routes file as a string
	// (base_path('routes/api.php'), api: __DIR__.'/../routes/api.php'), not
	// through a value the source does not state.
	Literal bool
	// From is the routes file that loads the target; its own prefix applies as
	// well. "" for a provider or a configuration file.
	From string
}

// IsPHPMountFile reports whether a file may mount PHP routes: a Laravel
// provider, bootstrap or routes file, or a Symfony routes configuration file.
func IsPHPMountFile(p string) bool {
	switch {
	case strings.HasSuffix(p, ".php"):
		return true
	case strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".yml"):
		return symfonyRoutesConfig(p)
	}
	return false
}

// symfonyRoutesConfig is config/routes.yaml or a file under config/routes/.
func symfonyRoutesConfig(p string) bool {
	dir, base := path.Split(p)
	stem := strings.TrimSuffix(strings.TrimSuffix(base, ".yaml"), ".yml")
	return (stem == "routes" && strings.HasSuffix(dir, "config/")) ||
		strings.HasSuffix(dir, "config/routes/") || strings.Contains(dir, "config/routes/")
}

// PHPRouteMounts reads the mounts a file declares.
func PHPRouteMounts(p string, src []byte) []PHPRouteMount {
	if isLaravelRoutesFile(p) {
		_, mounts := laravelScan(p, strings.Split(string(src), "\n"))
		return mounts
	}
	if strings.HasSuffix(p, ".php") {
		return laravelMounts(p, src)
	}
	return symfonyMounts(p, src)
}

// laravelAppRoot is the directory base_path() names for a file of the
// application: the parent of app/, bootstrap/ or routes/.
func laravelAppRoot(p string) (string, bool) {
	for _, marker := range []string{"app/", "bootstrap/", "routes/"} {
		if strings.HasPrefix(p, marker) {
			return "", true
		}
		if i := strings.LastIndex(p, "/"+marker); i >= 0 {
			return p[:i], true
		}
	}
	return "", false
}

func laravelMounts(p string, src []byte) []PHPRouteMount {
	if !strings.Contains(string(src), "routes/") {
		return nil
	}
	root, ok := laravelAppRoot(p)
	if !ok {
		return nil
	}
	stmts, ok := dslProgram("php", src)
	if !ok {
		return nil
	}
	var out []PHPRouteMount
	dslWalk(stmts, func(n *dslNode) bool {
		if n.Kind != dslCall {
			return true
		}
		switch n.S {
		case "group":
			// Route::prefix('api')->...->group(base_path('routes/api.php'))
			a := n.arg(0)
			if a == nil || a.Kind != dslCall || a.S != "base_path" || a.Recv != nil {
				return true
			}
			file, ok := a.arg(0).str()
			if !ok || !strings.HasSuffix(file, ".php") {
				return true
			}
			prefix, ok := laravelChainPrefix(n)
			if !ok {
				return true
			}
			out = append(out, PHPRouteMount{Target: path.Join(root, file), Prefix: prefix, Line: n.Line, Literal: true})
		case "withRouting":
			// Laravel 11: ->withRouting(api: __DIR__.'/../routes/api.php',
			// apiPrefix: 'v1'); /api when apiPrefix is not given.
			api := n.key("api")
			if api == nil {
				return true
			}
			prefix := "api"
			if v := n.key("apiPrefix"); v != nil {
				s, ok := v.str()
				if !ok {
					return true
				}
				prefix = s
			}
			out = append(out, PHPRouteMount{Target: path.Join(root, "routes/api.php"), Prefix: prefix, Line: n.Line,
				Literal: dslMentions(api, "routes/api.php")})
		}
		return true
	})
	return out
}

// laravelChainPrefix joins the literal prefix() calls of the chain a group()
// call ends. ok is false when one is not a literal.
func laravelChainPrefix(group *dslNode) (string, bool) {
	_, calls := group.chain()
	prefix := ""
	for _, c := range calls {
		if c.S != "prefix" {
			continue
		}
		s, ok := c.arg(0).str()
		if !ok {
			return "", false
		}
		prefix = webJoin(prefix, s)
	}
	return prefix, true
}

// symfonyMounts reads `name: {resource: ..., prefix: ...}` entries. Only a
// prefix written as one string is read; a prefix per locale is a map and
// serves each route at several paths.
func symfonyMounts(p string, src []byte) []PHPRouteMount {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil || len(doc.Content) == 0 {
		return nil
	}
	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		return nil
	}
	// The application root is the parent of config/.
	cfg := path.Dir(p)
	for path.Base(cfg) != "config" && cfg != "." && cfg != "/" {
		cfg = path.Dir(cfg)
	}
	root := path.Dir(cfg)
	if path.Base(cfg) != "config" {
		return nil
	}
	var out []PHPRouteMount
	for i := 0; i+1 < len(top.Content); i += 2 {
		entry := top.Content[i+1]
		if entry.Kind != yaml.MappingNode {
			continue
		}
		var resource, prefix *yaml.Node
		typ := ""
		for j := 0; j+1 < len(entry.Content); j += 2 {
			switch entry.Content[j].Value {
			case "resource":
				resource = entry.Content[j+1]
			case "prefix":
				prefix = entry.Content[j+1]
			case "type":
				typ = entry.Content[j+1].Value
			}
		}
		if resource == nil || prefix == nil || prefix.Kind != yaml.ScalarNode {
			continue
		}
		dir := ""
		switch {
		case resource.Kind == yaml.ScalarNode && resource.Value == "routing.controllers":
			// The framework's alias for the attribute routes of src/Controller.
			dir = path.Join(root, "src/Controller")
		case resource.Kind == yaml.ScalarNode && (typ == "attribute" || typ == "annotation" || strings.HasSuffix(resource.Value, "/")):
			dir = path.Join(path.Dir(p), resource.Value)
		case resource.Kind == yaml.MappingNode:
			for j := 0; j+1 < len(resource.Content); j += 2 {
				if resource.Content[j].Value == "path" {
					dir = path.Join(path.Dir(p), resource.Content[j+1].Value)
				}
			}
		}
		if dir == "" || strings.HasPrefix(dir, "..") || prefix.Value == "" {
			continue
		}
		dir = strings.TrimPrefix(dir, "./")
		out = append(out, PHPRouteMount{Target: dir, Dir: true, Prefix: prefix.Value, Line: entry.Line})
	}
	return out
}

// PHPMountCovers reports whether a mount applies to the routes of file f.
func (m PHPRouteMount) PHPMountCovers(f string) bool {
	if !m.Dir {
		return f == m.Target
	}
	return m.Target == "." || strings.HasPrefix(f, m.Target+"/")
}

// dslMentions reports whether a node, or one it holds, is text that ends with
// suffix: a string literal, or a piece of a concatenation.
func dslMentions(n *dslNode, suffix string) bool {
	if n == nil {
		return false
	}
	if strings.HasSuffix(strings.Trim(n.S, `'" `), suffix) {
		return true
	}
	if dslMentions(n.Recv, suffix) {
		return true
	}
	for _, list := range [][]*dslNode{n.Args, n.Body} {
		for _, c := range list {
			if dslMentions(c, suffix) {
				return true
			}
		}
	}
	for _, k := range n.Keys {
		if dslMentions(k.Val, suffix) {
			return true
		}
	}
	return false
}
