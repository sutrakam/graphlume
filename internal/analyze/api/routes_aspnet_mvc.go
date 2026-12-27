package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- ASP.NET MVC / Web API controllers
//
// Attribute-routed controllers: a class-level [Route("api/[controller]")] is
// the prefix, each [HttpGet("{id}")]-style attribute on a method is a route
// below it. The [controller] token is the class name without its Controller
// suffix and [action] the method name, substituted the way the framework
// does. A class is only read when it is a controller: [ApiController], a name
// ending in Controller, or a Controller base type.

var (
	mvcAttr       = relazy.New(`\[\s*(Http(?:Get|Post|Put|Patch|Delete)|Route|ApiController|Area)\b\s*(?:\(\s*(?:template\s*[:=]\s*)?((?:"[^"]*"|[^)"])*)\))?\s*[\],]`)
	mvcClassDecl  = relazy.New(`\bclass\s+(\w+)\s*(?::\s*([^{]*))?`)
	mvcMethodDecl = relazy.New(`^\s*(?:(?:public|protected|private|internal|static|virtual|override|async|sealed|new)\s+)*[\w<>\[\],.?]+\s+(\w+)\s*(?:<[^>]*>)?\s*\(`)
)

type mvcAttrs struct {
	verbs    []string // HTTP methods named by [HttpX]
	paths    []string // template of each [HttpX("...")], parallel to verbs
	route    string
	hasRoute bool
	api      bool
	line     int
}

func mvcRead(line string, a *mvcAttrs, lineNo int, consts func() *constSet) bool {
	found := false
	for _, m := range mvcAttr.FindAllStringSubmatch(line, -1) {
		// The template is the positional argument; Name = "x" and Order = 1
		// name something else.
		tmpl := ""
		if expr, ok := annotationArg(splitTopLevelArgs(m[2] + ")")); ok {
			if tmpl, ok = stringLiteral(expr, scanCSharp); !ok {
				tmpl = consts().path(expr).val
			}
		}
		found = true
		if a.line == 0 {
			a.line = lineNo
		}
		switch {
		case m[1] == "ApiController":
			a.api = true
		case m[1] == "Route":
			a.route, a.hasRoute = tmpl, true
		case strings.HasPrefix(m[1], "Http"):
			a.verbs = append(a.verbs, strings.ToUpper(strings.TrimPrefix(m[1], "Http")))
			a.paths = append(a.paths, tmpl)
		}
	}
	return found
}

func mvcSubstitute(tmpl, controller, action string) string {
	tmpl = strings.ReplaceAll(tmpl, "[controller]", controller)
	return strings.ReplaceAll(tmpl, "[action]", action)
}

func extractAspNetMVC(lines []string) []Route {
	var out []Route
	var pending mvcAttrs
	var classPrefix, className string
	isController := false
	var set *constSet
	consts := func() *constSet {
		if set == nil {
			set = readConsts(newCodeView(strings.Join(lines, "\n"), scanCSharp))
		}
		return set
	}

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			mvcRead(trimmed, &pending, i+1, consts)
			continue
		}
		if m := mvcClassDecl.FindStringSubmatch(trimmed); m != nil && !strings.Contains(trimmed, "=") {
			className = m[1]
			base := m[2]
			isController = pending.api || strings.HasSuffix(className, "Controller") ||
				strings.Contains(base, "Controller")
			classPrefix = ""
			if pending.hasRoute {
				classPrefix = mvcSubstitute(pending.route, strings.TrimSuffix(className, "Controller"), "")
			}
			pending = mvcAttrs{}
			continue
		}
		if !isController || len(pending.verbs) == 0 {
			if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "}") {
				pending = mvcAttrs{}
			}
			continue
		}
		m := mvcMethodDecl.FindStringSubmatch(trimmed)
		if m == nil {
			pending = mvcAttrs{}
			continue
		}
		action := m[1]
		for k, verb := range pending.verbs {
			tmpl := pending.paths[k]
			if tmpl == "" && pending.hasRoute {
				tmpl = pending.route
			}
			tmpl = mvcSubstitute(tmpl, strings.TrimSuffix(className, "Controller"), action)
			p := ""
			switch {
			case strings.HasPrefix(tmpl, "~/"):
				p = webJoin("", tmpl[2:])
			case strings.HasPrefix(tmpl, "/"):
				p = webJoin("", tmpl)
			default:
				p = joinRoutePath(mvcSubstitute(classPrefix, "", action), tmpl)
			}
			if p == "" {
				continue
			}
			out = append(out, Route{
				Method: verb, Path: p, Handler: action, HandlerRecv: className,
				Framework: FrameworkASPNetMVC, Line: pending.line, Confidence: model.ConfidenceHigh,
			})
		}
		pending = mvcAttrs{}
	}
	return out
}
