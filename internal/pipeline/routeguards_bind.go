package pipeline

import (
	"github.com/sutrakam/graphlume/internal/relazy"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// guardMethods are the methods a framework calls on a guard that is a
// class: the code that runs is the method, not the class.
var guardMethods = map[string][]string{
	".php":  {"handle"},
	".cs":   {"InvokeAsync", "Invoke", "OnActionExecutionAsync", "OnActionExecuting", "OnAuthorizationAsync", "OnAuthorization", "HandleRequirementAsync"},
	".ts":   {"use", "canActivate", "intercept", "transform"},
	".js":   {"use", "canActivate", "intercept", "transform"},
	".py":   {"authenticate", "has_permission", "__call__", "process_request", "process_view"},
	".java": {"preHandle"},
	".kt":   {"preHandle"},
	".rs":   {"call", "new_transform", "from_request"},
	".rb":   {"call"},
}

// bind orders each route's guards as they run, drops repeats, and binds
// each to the definition of the repository it names, if any.
func (l *guardLinker) bind() ([]registry.RouteGuard, error) {
	ids := make([]int64, 0, len(l.hits))
	for id := range l.hits {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })

	// Expand Laravel names, then collect every name to look up.
	names := map[string]bool{}
	for _, id := range ids {
		var out []guardHit
		for _, h := range l.hits[id] {
			out = append(out, l.laravelExpand(h)...)
		}
		l.hits[id] = out
		for _, h := range out {
			names[h.decl.Name] = true
			if q := lastSeg(h.decl.Qual); q != "" {
				names[q] = true
			}
		}
	}
	for _, ms := range guardMethods {
		for _, m := range ms {
			names[m] = true
		}
	}
	list := make([]string, 0, len(names))
	for n := range names {
		if n != "" {
			list = append(list, n)
		}
	}
	sort.Strings(list)
	defs, err := l.reg.DefinitionsNamed(l.ctx, l.runID, list)
	if err != nil {
		return nil, err
	}
	byFQN := map[string]registry.GuardDef{}
	for _, ds := range defs {
		for _, d := range ds {
			byFQN[d.FQN] = d
		}
	}

	var rows []registry.RouteGuard
	for _, id := range ids {
		hs := l.hits[id]
		sort.SliceStable(hs, func(a, b int) bool {
			if hs[a].rank != hs[b].rank {
				return hs[a].rank < hs[b].rank
			}
			return hs[a].seq < hs[b].seq
		})
		seen := map[string]bool{}
		ord := 0
		for _, h := range hs {
			key := h.decl.Name + "\x00" + h.file + "\x00" + strconv.Itoa(h.decl.Line)
			if seen[key] || h.decl.Name == "" {
				continue
			}
			seen[key] = true
			target, conf := l.pick(h, defs, byFQN)
			scope := h.decl.Scope
			if scope == "" {
				scope = api.GuardRoute
			}
			written := h.decl.Written
			if h.decl.Cond != "" && !strings.Contains(written, h.decl.Cond) {
				written += " (" + h.decl.Cond + ")"
			}
			rows = append(rows, registry.RouteGuard{
				EndpointID: id, Ord: ord, Scope: scope, Name: h.decl.Name, Written: written,
				FilePath: h.file, Line: h.decl.Line, Confidence: conf, GuardID: target,
			})
			ord++
		}
	}
	return rows, nil
}

var pyFromImport = relazy.New(`(?m)^\s*from\s+([\w.]+)\s+import\s+\(?([^)\n]+)`)

// pick chooses the definition a guard names. A definition in the file the
// guard is declared in, or in the files near it (the controller chain, the
// package a qualifier imports, the module a JS import names, the module a
// Python dotted path or import names) is taken; otherwise one the whole
// repository has only once, for the class-style names of PHP, C#, Java and
// TypeScript. A name from an installed package binds to nothing.
func (l *guardLinker) pick(h guardHit, defs map[string][]registry.GuardDef, byFQN map[string]registry.GuardDef) (int64, model.Confidence) {
	conf := h.conf
	name := h.decl.Name
	cands := defs[name]
	ext := extOf(h.file)

	// An extractor: the from_request of the impl block declared at the line.
	if cls, ok := strings.CutPrefix(h.decl.Pattern, "extractor:"); ok {
		for _, d := range defs["from_request"] {
			if d.Path == h.file && d.Start >= h.decl.Line && d.Start <= h.decl.Line+60 {
				return d.ID, conf
			}
		}
		for _, d := range defs[cls] {
			if d.Path == h.file {
				return d.ID, conf
			}
		}
		return 0, conf
	}

	in := func(files []string) []registry.GuardDef {
		var out []registry.GuardDef
		for _, d := range cands {
			for _, f := range files {
				switch {
				case strings.HasPrefix(f, "dir:"):
					if path.Dir(d.Path) == strings.TrimPrefix(f, "dir:") && extOf(d.Path) == ".go" {
						out = append(out, d)
					}
				case strings.HasPrefix(f, "jsmod:"):
					if mf, ok := l.resolveJSModule(strings.TrimPrefix(f, "jsmod:")); ok && d.Path == mf {
						out = append(out, d)
					}
				case d.Path == f:
					out = append(out, d)
				}
			}
		}
		return uniqueDefs(out)
	}
	for _, f := range h.near {
		if strings.HasPrefix(f, "external:") {
			return 0, conf // a package outside the repository
		}
	}
	// A JS name imported from a package is that package's.
	if jsExt[ext] {
		if t, ok := l.content(h.file); ok {
			imps := jsImports(h.file, t)
			root := name
			if h.decl.Qual != "" {
				root = jsRoot(h.decl.Qual)
			}
			if p, ok := imps[root]; ok {
				if p == "" {
					return 0, conf
				}
				if mf, ok := l.resolveJSModule(p); ok {
					var inMod []registry.GuardDef
					for _, d := range cands {
						if d.Path == mf {
							inMod = append(inMod, d)
						}
					}
					if len(inMod) == 0 && h.decl.Qual == "" {
						// module.exports = function (ctx, next) {...}: the
						// module's only top-level function.
						inMod = l.soleFunction(mf, defs)
					}
					if len(inMod) == 1 {
						return l.preferMethod(inMod[0], byFQN, ext), model.ConfidenceMedium
					}
					return 0, conf
				}
			}
		}
	}
	// A Fastify decorator: fastify.decorate('authorize', authorize) in a
	// plugin, then const { authorize } = fastify in the routes.
	if jsExt[ext] {
		var dec []registry.GuardDef
		for _, d := range cands {
			if t, ok := l.content(d.Path); ok && d.Kind == model.KindFunction &&
				(strings.Contains(t, "decorate('"+name+"'") || strings.Contains(t, `decorate("`+name+`"`)) {
				dec = append(dec, d)
			}
		}
		if dec = uniqueDefs(dec); len(dec) == 1 {
			return dec[0].ID, model.ConfidenceMedium
		}
	}
	// A Python name from an import or a dotted path.
	if ext == ".py" {
		if f, ok := l.pyModuleFile(h); ok {
			if f == "" {
				return 0, conf
			}
			for _, d := range cands {
				if d.Path == f {
					return l.preferMethod(d, byFQN, ext), model.ConfidenceMedium
				}
			}
			return 0, conf
		}
	}
	if got := in(h.near[:1]); len(got) == 1 {
		return l.preferMethod(got[0], byFQN, ext), conf
	}
	if got := in(h.near); len(got) == 1 {
		return l.preferMethod(got[0], byFQN, ext), conf
	}
	if len(cands) == 0 {
		return 0, conf
	}
	switch ext {
	case ".php", ".cs", ".java", ".kt", ".ts", ".rb", ".rs":
	default:
		return 0, conf
	}
	var classes []registry.GuardDef
	for _, d := range cands {
		if extOf(d.Path) != ext && !(ext == ".kt" && extOf(d.Path) == ".java") {
			continue
		}
		if strings.Contains(d.Path, "/dist/") || strings.HasPrefix(d.Path, "dist/") || strings.HasPrefix(d.Path, "vendor/") {
			continue
		}
		if d.Kind == model.KindClass || d.Kind == model.KindInterface || ext == ".rs" && d.Kind == model.KindFunction {
			classes = append(classes, d)
		}
	}
	if classes = uniqueDefs(classes); len(classes) == 1 {
		return l.preferMethod(classes[0], byFQN, ext), model.ConfidenceMedium
	}
	return 0, conf
}

func uniqueDefs(ds []registry.GuardDef) []registry.GuardDef {
	seen := map[int64]bool{}
	var out []registry.GuardDef
	for _, d := range ds {
		if !seen[d.ID] {
			seen[d.ID] = true
			out = append(out, d)
		}
	}
	return out
}

// preferMethod turns a class into the method its framework calls on it.
func (l *guardLinker) preferMethod(d registry.GuardDef, byFQN map[string]registry.GuardDef, ext string) int64 {
	if d.Kind != model.KindClass {
		return d.ID
	}
	for _, m := range guardMethods[ext] {
		if md, ok := byFQN[d.FQN+"."+m]; ok {
			return md.ID
		}
	}
	return d.ID
}

// soleFunction is the only function defined at the top of a module.
func (l *guardLinker) soleFunction(file string, _ map[string][]registry.GuardDef) []registry.GuardDef {
	fid, err := l.reg.FileIDsByPath(l.ctx, l.runID, []string{file})
	if err != nil || fid[file] == 0 {
		return nil
	}
	syms, err := l.reg.FileDefinitions(l.ctx, l.runID, fid[file])
	if err != nil {
		return nil
	}
	var out []registry.GuardDef
	for _, s := range syms {
		if s.Kind == model.KindFunction && !strings.Contains(strings.TrimPrefix(s.FQN, file+":"), ".") {
			out = append(out, registry.GuardDef{ID: s.ID, Name: s.Name, FQN: s.FQN, Kind: s.Kind, Path: file})
		}
	}
	if len(out) != 1 {
		return nil
	}
	return out
}

// pyModuleFile is the repository file a Python guard name comes from: its
// dotted path ('conduit.apps.authentication.backends.JWTAuthentication'),
// or the module the declaring file imports it from. ok is false when the
// source says nothing about where it comes from; "" is a module outside
// the repository.
func (l *guardLinker) pyModuleFile(h guardHit) (string, bool) {
	mod := ""
	if q := h.decl.Qual; strings.Count(q, ".") >= 1 && !strings.Contains(q, "(") && lastSeg(q) == h.decl.Name {
		mod = q[:strings.LastIndex(q, ".")]
	} else if t, ok := l.content(h.file); ok {
		root := h.decl.Name
		if q := h.decl.Qual; q != "" && strings.Contains(q, ".") {
			root = q[:strings.Index(q, ".")]
		}
		for _, m := range pyFromImport.FindAllStringSubmatch(t, -1) {
			for _, n := range strings.Split(m[2], ",") {
				n = strings.TrimSpace(n)
				if _, as, ok := strings.Cut(n, " as "); ok {
					n = strings.TrimSpace(as)
				}
				if n == root {
					mod = m[1]
					if strings.HasPrefix(mod, ".") {
						mod = pyRelative(h.file, mod)
					}
				}
			}
		}
	}
	if mod == "" {
		return "", false
	}
	p := strings.ReplaceAll(mod, ".", "/")
	for _, cand := range []string{p + ".py", p + "/__init__.py"} {
		if _, ok := l.content(cand); ok {
			return cand, true
		}
	}
	return "", true
}

func pyRelative(file, mod string) string {
	dots := len(mod) - len(strings.TrimLeft(mod, "."))
	dir := path.Dir(file)
	for i := 1; i < dots; i++ {
		dir = path.Dir(dir)
	}
	rest := strings.TrimLeft(mod, ".")
	base := strings.ReplaceAll(dir, "/", ".")
	if rest == "" {
		return base
	}
	return base + "." + rest
}
