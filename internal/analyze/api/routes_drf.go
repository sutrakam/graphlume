package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Django REST framework routers.
//
// `router.register(r"users", UserViewSet)` declares no URL anywhere: the
// router derives them from the viewset. A full viewset serves a list route
// and a detail route, and every @action method adds one more. This file
// expands a register call into those routes, reading the viewset's own class
// when it is in the same file, so a read-only viewset is not credited with
// DELETE.

var (
	drfRegister   = relazy.New(`^(\w+)\.register\s*\(\s*r?["']([^"']*)["']\s*,\s*([\w.]+)`)
	drfRouterDecl = relazy.New(`^(\w+)\s*=\s*(?:[\w.]*\.)?(?:Default|Simple)Router\s*\(([^)]*)\)`)
	drfIncludeURL = relazy.New(`^((?:re_)?path|url)\s*\(\s*r?["']([^"']*)["']\s*,\s*include\s*\(\s*(\w+)\.urls\b`)
	drfClassDecl  = relazy.New(`^class\s+(\w+)\s*\(([^)]*)\)\s*:`)
	drfActionDecl = relazy.New(`^@action\s*\((.*)\)\s*$`)
	drfDetailArg  = relazy.New(`\bdetail\s*=\s*(True|False)`)
	drfURLPathArg = relazy.New(`\burl_path\s*=\s*["']([^"']*)["']`)
)

type drfViewSet struct {
	methods []drfRouteSpec // standard list/detail routes, in order
	actions []drfAction
}

type drfRouteSpec struct {
	verb, handler string
	detail        bool
}

type drfAction struct {
	name    string
	verbs   []string
	detail  bool
	urlPath string
}

var drfStandard = []struct {
	name, verb string
	detail     bool
}{
	{"list", "GET", false},
	{"create", "POST", false},
	{"retrieve", "GET", true},
	{"update", "PUT", true},
	{"partial_update", "PATCH", true},
	{"destroy", "DELETE", true},
}

// drfViewSets reads each viewset class of the file: which standard routes
// its bases and methods give it, and its @action methods.
func drfViewSets(lines []string) map[string]drfViewSet {
	out := map[string]drfViewSet{}
	for i := 0; i < len(lines); i++ {
		m := drfClassDecl.FindStringSubmatch(strings.TrimSpace(lines[i]))
		if m == nil || strings.TrimLeft(lines[i], " \t") != lines[i] {
			continue
		}
		end := i + 1
		for end < len(lines) {
			l := lines[end]
			if strings.TrimSpace(l) != "" && strings.TrimLeft(l, " \t") == l {
				break
			}
			end++
		}
		bases := m[2]
		defined := map[string]bool{}
		var acts []drfAction
		var pending *drfAction
		for _, l := range lines[i+1 : end] {
			t := strings.TrimSpace(l)
			if a := drfActionDecl.FindStringSubmatch(t); a != nil {
				act := drfAction{verbs: []string{"GET"}}
				if d := drfDetailArg.FindStringSubmatch(a[1]); d != nil {
					act.detail = d[1] == "True"
				}
				if mm := pyMethodsArg.FindStringSubmatch(a[1]); mm != nil {
					act.verbs = nil
					for _, q := range pyQuoted.FindAllStringSubmatch(mm[1], -1) {
						act.verbs = append(act.verbs, strings.ToUpper(q[1]+q[2]))
					}
				}
				if u := drfURLPathArg.FindStringSubmatch(a[1]); u != nil {
					act.urlPath = u[1]
				}
				pending = &act
				continue
			}
			if f := pyFuncDecl.FindStringSubmatch(t); f != nil {
				defined[f[1]] = true
				if pending != nil {
					pending.name = f[1]
					if pending.urlPath == "" {
						pending.urlPath = f[1]
					}
					acts = append(acts, *pending)
					pending = nil
				}
			}
		}
		vs := drfViewSet{actions: acts}
		for _, s := range drfStandard {
			ok := false
			switch {
			case strings.Contains(bases, "ReadOnlyModelViewSet"):
				ok = s.name == "list" || s.name == "retrieve"
			case strings.Contains(bases, "ModelViewSet"):
				ok = true
			default:
				ok = defined[s.name]
			}
			if ok {
				vs.methods = append(vs.methods, drfRouteSpec{s.verb, s.name, s.detail})
			}
		}
		out[m[1]] = vs
	}
	return out
}

// extractDRF expands router.register calls into routes. The prefix an
// include(router.urls) entry of the same file adds is applied.
func extractDRF(lines []string) []Route {
	slash := map[string]string{}
	prefix := map[string]string{}
	any := false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if m := drfRouterDecl.FindStringSubmatch(t); m != nil {
			slash[m[1]] = "/"
			if strings.Contains(strings.ReplaceAll(m[2], " ", ""), "trailing_slash=False") {
				slash[m[1]] = ""
			}
		}
		if m := drfIncludeURL.FindStringSubmatch(t); m != nil {
			prefix[m[3]] = djangoRoutePath(m[2], m[1] != "path")
		}
		if strings.Contains(t, ".register(") {
			any = true
		}
	}
	if !any {
		return nil
	}
	sets := drfViewSets(lines)
	var out []Route
	for i, line := range lines {
		t := strings.TrimSpace(line)
		m := drfRegister.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		router, base, class := m[1], m[2], lastIdent(m[3])
		tail, ok := slash[router]
		if !ok {
			continue // not a DRF router
		}
		vs, known := sets[class]
		conf := model.ConfidenceMedium
		if !known {
			conf = model.ConfidenceLow
			for _, s := range drfStandard {
				vs.methods = append(vs.methods, drfRouteSpec{s.verb, s.name, s.detail})
			}
		}
		root := joinRoutePath(prefix[router], base)
		add := func(verb, p, handler string) {
			out = append(out, Route{
				Method: verb, Path: p, Handler: class + "." + handler,
				Framework: FrameworkDjango, Line: i + 1, Confidence: conf, Router: router,
			})
		}
		for _, s := range vs.methods {
			p := root + tail
			if s.detail {
				p = root + "/{pk}" + tail
			}
			add(s.verb, p, s.handler)
		}
		for _, a := range vs.actions {
			p := root + "/" + a.urlPath + tail
			if a.detail {
				p = root + "/{pk}/" + a.urlPath + tail
			}
			for _, v := range a.verbs {
				add(v, p, a.name)
			}
		}
	}
	return out
}
