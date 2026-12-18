package pipeline

import (
	"context"
	"path"
	"regexp"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
)

var (
	// opt.Conventions.Add(new ApiRoutePrefixConvention("api"))
	aspnetConventionAdd = regexp.MustCompile(`Conventions\s*\.\s*(?:Add|Insert)\s*\(\s*(?:\d+\s*,\s*)?new\s+(\w+)\s*\(((?:[^()]|\([^()]*\))*)\)\s*\)`)
	// class X(string prefix) : IApplicationModelConvention, or a plain class
	// whose constructor takes the prefix.
	aspnetConventionClass = regexp.MustCompile(`class\s+(\w+)\s*(?:\(([^)]*)\))?\s*:\s*[^{]*\bIApplicationModelConvention\b`)
	aspnetRouteAttr       = regexp.MustCompile(`new\s+RouteAttribute\s*\(\s*("[^"]*"|\w+)\s*\)`)
	aspnetStringLit       = regexp.MustCompile(`^"([^"]*)"$`)
	aspnetConfigFallback  = regexp.MustCompile(`\[\s*"([\w:]+)"\s*\]\s*\?\?\s*"([^"]*)"`)
)

// aspnetConventionPrefixes finds, for each ASP.NET Core project, the route
// prefix an IApplicationModelConvention adds to every controller route:
//
//	opt.Conventions.Add(new ApiRoutePrefixConvention(builder.Configuration["ApiPrefix"] ?? "api"));
//	class ApiRoutePrefixConvention(string prefix) : IApplicationModelConvention
//	{ ... new AttributeRouteModel(new RouteAttribute(prefix)) ... }
//
// The prefix is the convention's literal, or the argument the application
// passes it: a literal, or a configuration key with a literal fallback, read
// from the project's appsettings*.json when one sets the key. A project the
// files give two prefixes for gets none. The result maps a project
// directory (the folder of the nearest .csproj) to its prefix.
func aspnetConventionPrefixes(ctx context.Context, reg *registry.Registry, runID int64) (map[string]string, int, error) {
	classes, err := reg.CSharpFilesMatching(ctx, runID, `content : "iapplicationmodelconvention"`)
	if err != nil || len(classes) == 0 {
		return nil, 0, err
	}
	// The convention's prefix: a literal, or the index of the constructor
	// parameter that carries it.
	type conv struct {
		literal string
		param   int
	}
	convs := map[string]conv{}
	for _, f := range classes {
		for _, m := range aspnetConventionClass.FindAllStringSubmatchIndex(f.Content, -1) {
			name := f.Content[m[2]:m[3]]
			params := ""
			if m[4] >= 0 {
				params = f.Content[m[4]:m[5]]
			}
			body := f.Content[m[1]:]
			ra := aspnetRouteAttr.FindStringSubmatch(body)
			if ra == nil {
				continue
			}
			if q := aspnetStringLit.FindStringSubmatch(ra[1]); q != nil {
				convs[name] = conv{literal: q[1], param: -1}
				continue
			}
			if params == "" {
				// A classic constructor: `public X(string prefix)`.
				if cm := regexp.MustCompile(`\b` + name + `\s*\(([^)]*)\)\s*\{`).FindStringSubmatch(body); cm != nil {
					params = cm[1]
				}
			}
			for k, p := range strings.Split(params, ",") {
				fs := strings.Fields(p)
				if len(fs) > 0 && fs[len(fs)-1] == ra[1] {
					convs[name] = conv{param: k}
				}
			}
		}
	}
	if len(convs) == 0 {
		return nil, 0, nil
	}
	paths, err := reg.FilePaths(ctx, runID)
	if err != nil {
		return nil, 0, err
	}
	projects := map[string]bool{}
	var settings []string
	for _, p := range paths {
		switch {
		case strings.HasSuffix(p, ".csproj"):
			projects[path.Dir(p)] = true
		case strings.HasPrefix(path.Base(p), "appsettings") && strings.HasSuffix(p, ".json"):
			settings = append(settings, p)
		}
	}
	projectOf := func(file string) string {
		for d := path.Dir(file); ; d = path.Dir(d) {
			if projects[d] {
				return d
			}
			if d == "." || d == "/" || d == "" {
				return path.Dir(file)
			}
		}
	}
	adds, err := reg.CSharpFilesMatching(ctx, runID, `content : "conventions"`)
	if err != nil {
		return nil, 0, err
	}
	out := map[string]string{}
	bad := map[string]bool{}
	for _, f := range adds {
		if capability.IsTestPath(f.Path) {
			continue
		}
		for _, m := range aspnetConventionAdd.FindAllStringSubmatch(f.Content, -1) {
			c, ok := convs[m[1]]
			if !ok {
				continue
			}
			prefix, ok := c.literal, c.param < 0
			if c.param >= 0 {
				args := splitCSharpArgs(m[2])
				if c.param < len(args) {
					prefix, ok = aspnetArgValue(ctx, reg, runID, args[c.param], projectOf(f.Path), settings)
				}
			}
			proj := projectOf(f.Path)
			if !ok || (out[proj] != "" && out[proj] != prefix) {
				bad[proj] = true
				continue
			}
			out[proj] = prefix
		}
	}
	for p := range bad {
		delete(out, p)
	}
	return out, len(bad), nil
}

// aspnetArgValue reads the prefix a convention is constructed with.
func aspnetArgValue(ctx context.Context, reg *registry.Registry, runID int64, arg, project string, settings []string) (string, bool) {
	arg = strings.TrimSpace(arg)
	if q := aspnetStringLit.FindStringSubmatch(arg); q != nil {
		return q[1], true
	}
	m := aspnetConfigFallback.FindStringSubmatch(arg)
	if m == nil {
		return "", false
	}
	key := m[1]
	if i := strings.LastIndex(key, ":"); i >= 0 {
		key = key[i+1:]
	}
	set := regexp.MustCompile(`"` + regexp.QuoteMeta(key) + `"\s*:\s*"([^"]*)"`)
	val := ""
	for _, s := range settings {
		if !strings.HasPrefix(s, project+"/") && project != "." {
			continue
		}
		content, err := reg.FileContent(ctx, runID, s)
		if err != nil {
			continue
		}
		if v := set.FindStringSubmatch(content); v != nil {
			if val != "" && val != v[1] {
				return "", false // environments disagree
			}
			val = v[1]
		}
	}
	if val != "" {
		return val, true
	}
	return m[2], true
}

// splitCSharpArgs splits an argument list at top-level commas.
func splitCSharpArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	inStr := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case inStr:
			if c == '\\' {
				i++
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// MountASPNetConventions gives each ASP.NET Core controller route the prefix
// its application's IApplicationModelConvention adds. A controller route's
// handler is a `Type.Action`; minimal-API routes, which conventions do not
// touch, are left alone. Every name is recomputed from the route's own path,
// so a removed convention takes its prefix with it.
func MountASPNetConventions(ctx context.Context, reg *registry.Registry, runID int64) (RouteMountStats, error) {
	var st RouteMountStats
	endpoints, err := reg.CSharpEndpoints(ctx, runID)
	if err != nil || len(endpoints) == 0 {
		return st, err
	}
	prefixes, ambiguous, err := aspnetConventionPrefixes(ctx, reg, runID)
	if err != nil {
		return st, err
	}
	st.Ambiguous += ambiguous
	renames := map[int64]string{}
	for _, e := range endpoints {
		raw, ok := strings.CutPrefix(e.FQN, e.Path+"#")
		if !ok || !strings.Contains(e.Handler, ".") {
			continue
		}
		want := raw
		for proj, prefix := range prefixes {
			if proj == "." || strings.HasPrefix(e.Path, proj+"/") {
				if method, p, ok := strings.Cut(raw, " "); ok {
					want = method + " " + api.JoinRoutePath(prefix, p)
				}
				st.Mounts++
				break
			}
		}
		if want != e.Name {
			renames[e.ID] = want
		}
	}
	st.Renamed = len(renames)
	return st, reg.RenameEndpoints(ctx, renames)
}
