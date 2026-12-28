package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

var (
	// A file is read as JAX-RS (or Micronaut) only when it imports the
	// annotations' own package: a bare `@GET` or `@Controller` proves nothing.
	jaxrsImport     = relazy.New(`(?m)^\s*import\s+(?:javax|jakarta)\.ws\.rs[.;]`)
	micronautImport = relazy.New(`(?m)^\s*import\s+io\.micronaut\.http\.annotation[.;]`)

	javaAnnotation = relazy.New(`@(\w+)\s*(?:\(([^)]*)\))?`)
	jaxrsVerbs     = map[string]string{"GET": "GET", "POST": "POST", "PUT": "PUT", "PATCH": "PATCH", "DELETE": "DELETE"}
	micronautVerbs = map[string]string{"Get": "GET", "Post": "POST", "Put": "PUT", "Patch": "PATCH", "Delete": "DELETE"}
)

// extractJAXRS reads `@Path` resources with `@GET`-style verb annotations.
func extractJAXRS(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !jaxrsImport.MatchString(src) {
		return nil
	}
	return scanJavaAnnotated(lines, FrameworkJAXRS, "Path", jaxrsVerbs, "Path",
		javaPathOf(lines, "value"))
}

// extractMicronaut reads `@Controller("/p")` classes with `@Get("/x")` methods.
func extractMicronaut(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !micronautImport.MatchString(src) {
		return nil
	}
	return scanJavaAnnotated(lines, FrameworkMicronaut, "Controller", micronautVerbs, "",
		javaPathOf(lines, "uri", "value"))
}

// javaPathOf reads the path of an annotation's arguments: the attribute named,
// or the positional one, evaluated against the file's constants. Arguments that
// name neither (`consumes = "text/plain"`) give no path.
func javaPathOf(lines []string, attrs ...string) func(string) string {
	consts := jvmConsts(lines)
	return func(args string) string {
		expr, ok := annotationArg(splitTopLevelArgs(args+")"), attrs...)
		if !ok {
			return ""
		}
		return consts().path(expr).val
	}
}

// scanJavaAnnotated walks a file's annotations. classAnn names the annotation
// whose path prefixes a class; methodPathAnn, when non-empty, is a separate
// per-method path annotation (JAX-RS `@Path`), otherwise the verb annotation
// carries the path itself (Micronaut). A method with a path but no verb is a
// sub-resource locator, not an endpoint, and is not reported.
func scanJavaAnnotated(lines []string, fw Framework, classAnn string, verbs map[string]string,
	methodPathAnn string, pathOf func(string) string) []Route {
	var (
		out         []Route
		prefix      string
		pendClass   string
		pendClassOK bool
		pendPath    string
		pendVerb    string
		verbPath    string
	)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") {
			continue
		}
		for _, m := range javaAnnotation.FindAllStringSubmatch(line, -1) {
			name, args := m[1], m[2]
			switch {
			case name == classAnn:
				p := pathOf(args)
				pendClass, pendClassOK = p, true
				if methodPathAnn != "" {
					pendPath = p // may be a method path; decided at the declaration
				}
			case verbs[name] != "":
				pendVerb = verbs[name]
				if methodPathAnn == "" {
					verbPath = pathOf(args)
				}
			}
		}
		rest := strings.TrimSpace(javaAnnotation.ReplaceAllString(line, " "))
		if rest == "" {
			continue
		}
		if javaTypeDecl.MatchString(rest) {
			prefix = ""
			if pendClassOK {
				prefix = pendClass
			}
			pendClass, pendClassOK, pendPath, pendVerb, verbPath = "", false, "", "", ""
			continue
		}
		if md := javaMethodDecl.FindStringSubmatch(rest); md != nil && pendVerb != "" {
			sub := verbPath
			if methodPathAnn != "" {
				sub = pendPath
			}
			out = append(out, Route{
				Method: pendVerb, Path: joinRoutePath(prefix, sub), Handler: md[1],
				Framework: fw, Line: i + 1, Confidence: model.ConfidenceHigh,
			})
		}
		if strings.Contains(rest, "(") || strings.Contains(rest, ";") || strings.Contains(rest, "{") {
			pendClass, pendClassOK, pendPath, pendVerb, verbPath = "", false, "", "", ""
		}
	}
	return out
}
