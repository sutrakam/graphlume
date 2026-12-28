package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Django REST framework routers.
//
// `router.register(r"users", UserViewSet)` declares no URL anywhere: the
// router derives them from the viewset. A viewset serves a list route and a
// detail route for the actions its class has (its own methods and those its
// bases give it), and every @action method adds one more. This file expands a
// register call into those routes when the viewset and every one of its bases
// can be read in the same file. A viewset whose class, or a base of it, is in
// another file is left to a pass that sees the whole run (DRFRegistrations,
// ResolveDRFViewSet): guessing its actions would report routes the class does
// not serve.

var (
	drfRegister   = relazy.New(`^(\w+)\.register\s*\(\s*r?["']([^"']*)["']\s*,\s*([\w.]+)`)
	drfRouterDecl = relazy.New(`^(\w+)\s*=\s*(?:[\w.]*\.)?(?:Default|Simple)Router\s*\(([^)]*)\)`)
	drfIncludeURL = relazy.New(`(?:^|[\[(,\s])((?:re_)?path|url)\s*\(\s*r?["']([^"']*)["']\s*,\s*include\s*\(\s*(\w+)\.urls\b`)
	pyClassStart  = relazy.New(`^class\s+(\w+)\s*([(:])`)
	drfActionDecl = relazy.New(`^@action\s*\((.*)\)\s*$`)
	drfDetailArg  = relazy.New(`\bdetail\s*=\s*(True|False)`)
	drfURLPathArg = relazy.New(`\burl_path\s*=\s*["']([^"']*)["']`)
	pyLookupAttr  = relazy.New(`^(lookup_field|lookup_url_kwarg)\s*=\s*["']([^"']+)["']`)
)

// PyClass is a top-level class of a Python file, as a view or viewset reads:
// its bases, the methods its body defines, its @action methods and the
// lookup attributes a router names the detail parameter by.
type PyClass struct {
	Name string
	// File is the repository path of the class's file, set by the caller
	// that read it; "" for the file being extracted.
	File    string
	Line    int
	Bases   []string // as written: "mixins.ListModelMixin"
	Defined map[string]bool
	Actions []DRFAction
	// LookupField and LookupURLKwarg are the class's own lookup_field and
	// lookup_url_kwarg, "" when its body does not set them.
	LookupField, LookupURLKwarg string
}

// DRFAction is one @action method of a viewset.
type DRFAction struct {
	Name    string
	Verbs   []string
	Detail  bool
	URLPath string
}

// drfStandard is the router's mapping of viewset actions to routes.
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

// drfKnownBases are the classes of rest_framework (and of Python itself) a
// viewset derives from, with the actions each gives it.
var drfKnownBases = map[string][]string{
	"ModelViewSet":         {"list", "create", "retrieve", "update", "partial_update", "destroy"},
	"ReadOnlyModelViewSet": {"list", "retrieve"},
	"GenericViewSet":       nil,
	"ViewSet":              nil,
	"ViewSetMixin":         nil,
	"GenericAPIView":       nil,
	"APIView":              nil,
	"View":                 nil,
	"object":               nil,
	"ListModelMixin":       {"list"},
	"CreateModelMixin":     {"create"},
	"RetrieveModelMixin":   {"retrieve"},
	"UpdateModelMixin":     {"update", "partial_update"},
	"DestroyModelMixin":    {"destroy"},
}

// PyClasses reads the top-level classes of a Python file.
func PyClasses(src []byte) map[string]PyClass {
	return pyClasses(pyCodeLines(strings.Split(string(src), "\n")))
}

func pyClasses(lines []string) map[string]PyClass {
	out := map[string]PyClass{}
	for i := 0; i < len(lines); i++ {
		if strings.TrimLeft(lines[i], " \t") != lines[i] {
			continue
		}
		m := pyClassStart.FindStringSubmatch(strings.TrimSpace(lines[i]))
		if m == nil {
			continue
		}
		c := PyClass{Name: m[1], Line: i + 1, Defined: map[string]bool{}}
		headerEnd := i
		if m[2] == "(" {
			// class X(A,\n        B):
			header, end := readBalancedParen(lines, i, 20)
			headerEnd = end
			if k := strings.Index(header, "("); k >= 0 {
				for _, b := range splitTopLevelArgs(header[k+1:]) {
					if b != "" && !strings.Contains(b, "=") { // metaclass=...
						c.Bases = append(c.Bases, b)
					}
				}
			}
		}
		end := headerEnd + 1
		for end < len(lines) {
			l := lines[end]
			if strings.TrimSpace(l) != "" && strings.TrimLeft(l, " \t") == l {
				break
			}
			end++
		}
		indent := -1
		var pending *DRFAction
		for j := headerEnd + 1; j < end; j++ {
			l := lines[j]
			t := strings.TrimSpace(l)
			if t == "" {
				continue
			}
			lead := len(l) - len(strings.TrimLeft(l, " \t"))
			if indent < 0 {
				indent = lead
			}
			if lead != indent {
				continue // a statement nested in a method
			}
			if strings.HasPrefix(t, "@action") {
				dec := t
				if strings.Count(t, "(") > strings.Count(t, ")") {
					dec, _ = readBalancedParen(lines, j, 10)
					dec = strings.TrimSpace(dec)
				}
				if a := drfActionDecl.FindStringSubmatch(dec); a != nil {
					act := DRFAction{Verbs: []string{"GET"}}
					if d := drfDetailArg.FindStringSubmatch(a[1]); d != nil {
						act.Detail = d[1] == "True"
					}
					if list, ok := pyMethodsList(a[1]); ok {
						act.Verbs = nil
						for _, q := range pyQuoted.FindAllStringSubmatch(list, -1) {
							act.Verbs = append(act.Verbs, strings.ToUpper(q[1]+q[2]))
						}
					}
					if u := drfURLPathArg.FindStringSubmatch(a[1]); u != nil {
						act.URLPath = u[1]
					}
					pending = &act
				}
				continue
			}
			if f := pyFuncDecl.FindStringSubmatch(t); f != nil {
				c.Defined[f[1]] = true
				if pending != nil {
					pending.Name = f[1]
					if pending.URLPath == "" {
						pending.URLPath = f[1]
					}
					c.Actions = append(c.Actions, *pending)
					pending = nil
				}
				continue
			}
			if la := pyLookupAttr.FindStringSubmatch(t); la != nil {
				if la[1] == "lookup_field" {
					c.LookupField = la[2]
				} else {
					c.LookupURLKwarg = la[2]
				}
			}
		}
		out[c.Name] = c
		i = end - 1
	}
	return out
}

// PyClassFinder looks a base class up by the name a class's file writes it
// as. It returns the class and the finder for the class's own file, whose
// imports name that class's bases.
type PyClassFinder func(name string) (PyClass, PyClassFinder, bool)

// DRFSpec is what a viewset serves: its standard actions, in the router's
// order, its @action methods, and the name of its detail parameter.
type DRFSpec struct {
	Standard []string
	Actions  []DRFAction
	Lookup   string
	// Owner is the class whose body defines an action, when that is a base
	// of the viewset rather than the viewset itself or a rest_framework mixin.
	Owner map[string]string
}

// ResolveDRFViewSet reads the actions a viewset class has from the class and
// every class it derives from. ok is false when a base is neither a
// rest_framework class nor one find can read: the actions it would add are not
// known, and none is guessed.
func ResolveDRFViewSet(c PyClass, find PyClassFinder) (DRFSpec, bool) {
	has := map[string]bool{}
	seenAction := map[string]bool{}
	spec := DRFSpec{Owner: map[string]string{}}
	root := c.Name
	field, kwarg := "", ""
	var walk func(c PyClass, find PyClassFinder, depth int) bool
	walk = func(c PyClass, find PyClassFinder, depth int) bool {
		if depth > 8 {
			return false
		}
		for _, s := range drfStandard {
			if c.Defined[s.name] && !has[s.name] {
				has[s.name] = true
				if c.Name != root {
					spec.Owner[s.name] = c.Name
				}
			}
		}
		for _, a := range c.Actions {
			if !seenAction[a.Name] {
				seenAction[a.Name] = true
				spec.Actions = append(spec.Actions, a)
				if c.Name != root {
					spec.Owner[a.Name] = c.Name
				}
			}
		}
		if field == "" {
			field = c.LookupField
		}
		if kwarg == "" {
			kwarg = c.LookupURLKwarg
		}
		for _, b := range c.Bases {
			if acts, known := drfKnownBases[lastIdent(b)]; known {
				for _, a := range acts {
					has[a] = true
				}
				continue
			}
			if find == nil {
				return false
			}
			bc, bf, ok := find(b)
			if !ok || !walk(bc, bf, depth+1) {
				return false
			}
		}
		return true
	}
	if !walk(c, find, 0) {
		return DRFSpec{}, false
	}
	for _, s := range drfStandard {
		if has[s.name] {
			spec.Standard = append(spec.Standard, s.name)
		}
	}
	spec.Lookup = "pk"
	switch {
	case kwarg != "":
		spec.Lookup = kwarg
	case field != "":
		spec.Lookup = field
	}
	return spec, true
}

// DRFRegistration is one router.register call of a urlconf: the path the
// router serves the viewset at (the in-file include prefix and the
// registered prefix) and the viewset as the call names it.
type DRFRegistration struct {
	Router string
	Path   string
	// Slash is "/" unless the router was built with trailing_slash=False.
	Slash string
	Class string
	Line  int
}

// DRFRegistrations reads the router.register calls of a Django urlconf.
func DRFRegistrations(path string, src []byte) []DRFRegistration {
	if !isDjangoURLConf(path) {
		return nil
	}
	return drfRegistrations(pyCodeLines(strings.Split(string(src), "\n")))
}

func drfRegistrations(lines []string) []DRFRegistration {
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
	var out []DRFRegistration
	for i, line := range lines {
		m := drfRegister.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		tail, ok := slash[m[1]]
		if !ok {
			continue // not a DRF router
		}
		out = append(out, DRFRegistration{
			Router: m[1], Path: joinRoutePath(prefix[m[1]], m[2]), Slash: tail,
			Class: m[3], Line: i + 1,
		})
	}
	return out
}

// DRFRoutes are the routes a router serves a resolved viewset at. Handler is
// `Class.action`, the viewset's method the router dispatches to.
func DRFRoutes(r DRFRegistration, spec DRFSpec, conf model.Confidence) []Route {
	class := lastIdent(r.Class)
	root := r.Path
	detail := root + "/{" + spec.Lookup + "}"
	var out []Route
	add := func(verb, p, handler string) {
		owner := class
		if o := spec.Owner[handler]; o != "" {
			owner = o
		}
		out = append(out, Route{
			Method: verb, Path: p, Handler: owner + "." + handler,
			Framework: FrameworkDjango, Line: r.Line, Confidence: conf, Router: r.Router,
		})
	}
	byName := map[string]struct {
		verb   string
		detail bool
	}{}
	for _, s := range drfStandard {
		byName[s.name] = struct {
			verb   string
			detail bool
		}{s.verb, s.detail}
	}
	for _, name := range spec.Standard {
		s := byName[name]
		p := root + r.Slash
		if s.detail {
			p = detail + r.Slash
		}
		add(s.verb, p, name)
	}
	for _, a := range spec.Actions {
		p := root + "/" + a.URLPath + r.Slash
		if a.Detail {
			p = detail + "/" + a.URLPath + r.Slash
		}
		for _, v := range a.Verbs {
			add(v, p, a.Name)
		}
	}
	return out
}

// extractDRF expands the router.register calls whose viewset, and every base
// of it, the file itself declares.
func extractDRF(lines []string) []Route {
	regs := drfRegistrations(lines)
	if len(regs) == 0 {
		return nil
	}
	classes := pyClasses(lines)
	var local PyClassFinder
	local = func(name string) (PyClass, PyClassFinder, bool) {
		c, ok := classes[name]
		return c, local, ok
	}
	var out []Route
	for _, r := range regs {
		c, ok := classes[r.Class]
		if !ok {
			continue // declared in another file: the whole-run pass reads it
		}
		spec, ok := ResolveDRFViewSet(c, local)
		if !ok {
			continue
		}
		out = append(out, DRFRoutes(r, spec, model.ConfidenceMedium)...)
	}
	return out
}

// DRFResolvedInFile reports whether extractDRF expanded the registration from
// the file alone, so a whole-run pass leaves it to the file's own routes.
func DRFResolvedInFile(src []byte, r DRFRegistration) bool {
	classes := PyClasses(src)
	c, ok := classes[r.Class]
	if !ok {
		return false
	}
	var local PyClassFinder
	local = func(name string) (PyClass, PyClassFinder, bool) {
		c, ok := classes[name]
		return c, local, ok
	}
	_, ok = ResolveDRFViewSet(c, local)
	return ok
}

// Class-based views.
//
// `path("login/", LoginAPIView.as_view())` serves every verb the view's
// class answers: its get/post/... methods, and for a rest_framework generic
// view the action methods (list, retrieve, update...) its verbs dispatch to.

var pyViewVerbs = []string{"get", "post", "put", "patch", "delete", "head", "options"}

// drfGenericViews are rest_framework's generic views and mixins, whose verbs
// call the class's action methods.
var drfGenericViews = map[string]bool{
	"ListAPIView": true, "CreateAPIView": true, "RetrieveAPIView": true, "DestroyAPIView": true,
	"UpdateAPIView": true, "ListCreateAPIView": true, "RetrieveUpdateAPIView": true,
	"RetrieveDestroyAPIView": true, "RetrieveUpdateDestroyAPIView": true,
	"ListModelMixin": true, "CreateModelMixin": true, "RetrieveModelMixin": true,
	"UpdateModelMixin": true, "DestroyModelMixin": true,
}

// PyViewMethod is a method of a view class (or of a class it derives from)
// that a request to its route runs.
type PyViewMethod struct {
	Class, File, Method string
}

// PyViewHandlers returns the methods a class-based view's route runs, read
// from the class and the classes find reaches. A base find cannot read adds
// nothing; what is returned is what the source shows.
func PyViewHandlers(c PyClass, find PyClassFinder) []PyViewMethod {
	var chain []PyClass
	generic := false
	seen := map[string]bool{}
	var walk func(c PyClass, find PyClassFinder, depth int)
	walk = func(c PyClass, find PyClassFinder, depth int) {
		key := c.File + ":" + c.Name
		if depth > 8 || seen[key] {
			return
		}
		seen[key] = true
		chain = append(chain, c)
		for _, b := range c.Bases {
			if drfGenericViews[lastIdent(b)] {
				generic = true
				continue
			}
			if _, known := drfKnownBases[lastIdent(b)]; known {
				continue
			}
			if find == nil {
				continue
			}
			if bc, bf, ok := find(b); ok {
				walk(bc, bf, depth+1)
			}
		}
	}
	walk(c, find, 0)
	names := pyViewVerbs
	if generic {
		names = append(append([]string{}, pyViewVerbs...), "list", "create", "retrieve", "update", "partial_update", "destroy")
	}
	var out []PyViewMethod
	taken := map[string]bool{}
	for _, k := range chain {
		for _, n := range names {
			if k.Defined[n] && !taken[n] {
				taken[n] = true // the nearest class's method is the one run
				out = append(out, PyViewMethod{Class: k.Name, File: k.File, Method: n})
			}
		}
	}
	return out
}
