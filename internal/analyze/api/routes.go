// Package api extracts HTTP endpoints from source: the routes a service
// exposes, and the handler behind each one.
//
// # Why this is framework-specific, and why that is the honest design
//
// There is no language-level concept of "an HTTP endpoint". Every framework
// invents its own spelling — a Java annotation, a Go method call on a router, a
// Python decorator, a JavaScript member call — and the only way to find them is
// to know the framework. That makes this Tier-3 work by the project's own
// definition: real value, per-framework cost, and a coverage story that must be
// stated rather than implied.
//
// The alternative, matching anything that looks like a URL path, produces
// endpoints from log format strings and documentation comments. An invented
// endpoint is worse than a missing one: it appears in an API surface report as
// a route that does not exist.
//
// # What is covered
//
// Spring (Java), net/http and the chi/gin/echo family (Go), FastAPI, Flask and
// Django urlconfs (Python), Express and NestJS controllers (JavaScript/TypeScript).
// Coverage is reported by SupportedFrameworks so `doctor` can state it rather
// than leaving a user to infer it from an empty result.
//
// NOT covered, and deliberately: OpenAPI documents, GraphQL schemas, gRPC
// service definitions, and API-gateway configuration. Each is a real discovery
// source from spec §21 and each is a separate body of work; claiming them by
// half-implementing them would be the overclaim this codebase is built to
// avoid.
//
// # Confidence
//
// An annotation or a router registration is an explicit, unambiguous statement
// by the author, so a route found this way is ConfidenceHigh. Nothing here is
// ever exact: exact is reserved for facts a compiler proved, and no compiler
// checked that this string is a route. A path assembled at run time is reported
// with its literal part and a lower confidence, because a partially-known route
// is still worth knowing about.
package api

import (
	"github.com/sutrakam/graphlume/internal/relazy"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Framework identifies which convention matched, so a report can say how a
// route was found rather than presenting all routes as equally certain.
type Framework string

const (
	FrameworkSpring        Framework = "spring"
	FrameworkGoHTTP        Framework = "go-http"
	FrameworkGoChi         Framework = "go-router"
	FrameworkFastAPI       Framework = "fastapi"
	FrameworkFlask         Framework = "flask"
	FrameworkDjango        Framework = "django"
	FrameworkExpress       Framework = "express"
	FrameworkNest          Framework = "nest"
	FrameworkNext          Framework = "nextjs"
	FrameworkCSharpMinimal Framework = "csharp-minimal"
	FrameworkRustActix     Framework = "rust-actix"
	FrameworkRustAxum      Framework = "rust-axum"
	FrameworkASPNetMVC     Framework = "aspnet-mvc"
	FrameworkRails         Framework = "rails"
	FrameworkLaravel       Framework = "laravel"
	FrameworkSymfony       Framework = "symfony"
	FrameworkPhoenix       Framework = "phoenix"
	FrameworkSvelteKit     Framework = "sveltekit"
	FrameworkNuxt          Framework = "nuxt"
	FrameworkRemix         Framework = "remix"
	FrameworkTRPC          Framework = "trpc"
	FrameworkRustRocket    Framework = "rust-rocket"
	FrameworkJAXRS         Framework = "jax-rs"
	FrameworkMicronaut     Framework = "micronaut"
	FrameworkKtor          Framework = "ktor"
	FrameworkFastify       Framework = "fastify"
	FrameworkNodeHTTP      Framework = "node-http"
	FrameworkHono          Framework = "hono"
	FrameworkExpo          Framework = "expo"
	FrameworkSinatra       Framework = "sinatra"
	FrameworkPlay          Framework = "play"
	FrameworkKoa           Framework = "koa"
	FrameworkVapor         Framework = "vapor"
	FrameworkHapi          Framework = "hapi"
	FrameworkGrape         Framework = "grape"
)

// Route is one discovered HTTP endpoint.
type Route struct {
	// Method is the HTTP verb, uppercased. Empty means the framework registered
	// a handler for every method (Spring's bare @RequestMapping, Express's
	// app.all), which is reported as "ANY" rather than guessed at.
	Method string
	// Path is the route as written, including the framework's parameter syntax.
	// It is NOT normalised across frameworks: `/users/{id}`, `/users/:id` and
	// `/users/<id>` are how each is actually written, and rewriting them would
	// make the report disagree with the source a reader is about to open.
	Path string
	// Handler is the function or method name the route dispatches to, where
	// the framework's syntax makes it recoverable.
	Handler string
	// HandlerRecv is the type the handler is a method of, where the route
	// writes it as `value.Method` and the value's type is plain in the file
	// (`capture := &CaptureHandler{...}`, `Health{}.Serve`, a method's own
	// receiver). Several types commonly share a method name (every HTTP
	// handler has Serve), so the name alone cannot say which one is meant.
	HandlerRecv string
	// HandlerSelector marks a handler written as `value.Method` whose value's
	// type is not plain in the file: the bare name then proves nothing about
	// which type's method it is.
	HandlerSelector bool
	// Middlewares is the ordered list of middleware handler names associated
	// with this route.
	Middlewares []string
	// Framework is the convention that matched.
	Framework Framework
	// Line is the 1-based line the route was declared on.
	Line int
	// Confidence reflects how certain the extraction is, never how correct the
	// route is at run time.
	Confidence model.Confidence
	// Dynamic marks a path that is assembled rather than literal. The literal
	// part is still reported.
	Dynamic bool
	// Router is the router variable the route is declared on, where the
	// framework names one (Python: `@users.get`, `users.add_api_route`). Two
	// routers in one file may each declare "GET /", and are served apart.
	Router string
	// Runtime marks a route registered with a path built from a value known
	// only when the code runs: a loop over a table that is not a literal, a
	// function argument. The path is reported as written.
	Runtime bool
}

// Signature renders a route the way a person writes it in a ticket.
func (r Route) Signature() string {
	m := r.Method
	if m == "" {
		m = "ANY"
	}
	return m + " " + r.Path
}

// SupportedFrameworks is the coverage statement. `graphlume doctor` prints it so
// "no endpoints found" can be read correctly: it means either that the service
// exposes none, or that it uses a framework not in this list, and a user must
// be able to tell those apart.
func SupportedFrameworks() []Framework {
	return []Framework{
		FrameworkSpring, FrameworkGoHTTP, FrameworkGoChi,
		FrameworkFastAPI, FrameworkFlask, FrameworkDjango, FrameworkExpress,
		FrameworkNest, FrameworkNext, FrameworkSvelteKit, FrameworkNuxt, FrameworkRemix, FrameworkTRPC,
		FrameworkCSharpMinimal, FrameworkRustActix, FrameworkRustRocket, FrameworkRustAxum,
		FrameworkASPNetMVC, FrameworkRails, FrameworkLaravel, FrameworkSymfony, FrameworkPhoenix,
		FrameworkJAXRS, FrameworkMicronaut, FrameworkKtor, FrameworkFastify,
		FrameworkNodeHTTP, FrameworkHono, FrameworkExpo,
		FrameworkSinatra, FrameworkPlay, FrameworkKoa, FrameworkVapor, FrameworkHapi, FrameworkGrape,
		FrameworkGRPC, FrameworkGraphQL, FrameworkWebSocket, FrameworkMCP,
	}
}

// FrameworkLanguages names, for every framework SupportedFrameworks lists,
// the grammars (as `graphlume languages` names them) whose files Extract
// reads for it. It is the route column of docs/reference/languages.md.
// Kotlin files are read by the JVM extractors; every JS-family file (.js,
// .ts, .tsx, .vue, .svelte, .astro) by the JS ones.
func FrameworkLanguages() map[Framework][]string {
	js := []string{"javascript", "tsx", "typescript"}
	jvm := []string{"java", "kotlin"}
	return map[Framework][]string{
		FrameworkSpring:    jvm,
		FrameworkJAXRS:     jvm,
		FrameworkMicronaut: jvm,
		FrameworkKtor:      {"kotlin"},
		FrameworkGoHTTP:    {"go"},
		FrameworkGoChi:     {"go"},
		FrameworkFastAPI:   {"python"},
		FrameworkFlask:     {"python"},
		FrameworkDjango:    {"python"},
		FrameworkExpress:   js,
		FrameworkNest:      js,
		FrameworkNext:      js,
		FrameworkRemix:     js,
		FrameworkTRPC:      js,
		FrameworkFastify:   js,
		FrameworkNodeHTTP:  js,
		FrameworkHono:      js,
		FrameworkExpo:      js,
		FrameworkSinatra:   {"ruby"},
		// Play's conf/routes has no grammar of its own; it is listed under the
		// languages of the controllers it points at.
		FrameworkPlay:          {"java", "scala"},
		FrameworkKoa:           js,
		FrameworkVapor:         {"swift"},
		FrameworkHapi:          js,
		FrameworkGrape:         {"ruby"},
		FrameworkSvelteKit:     {"javascript", "svelte", "typescript"},
		FrameworkNuxt:          {"javascript", "typescript"},
		FrameworkCSharpMinimal: {"c_sharp"},
		FrameworkASPNetMVC:     {"c_sharp"},
		FrameworkRustActix:     {"rust"},
		FrameworkRustRocket:    {"rust"},
		FrameworkRustAxum:      {"rust"},
		FrameworkRails:         {"ruby"},
		FrameworkLaravel:       {"php"},
		FrameworkSymfony:       {"php"},
		FrameworkPhoenix:       {"elixir"},
		FrameworkGRPC:          {"proto"},
		FrameworkGraphQL:       js,
		FrameworkWebSocket:     {"java", "javascript", "kotlin", "python", "tsx", "typescript"},
		FrameworkMCP:           {"go", "javascript", "python", "tsx", "typescript"},
	}
}

// httpMethods are the verbs treated as routes. HEAD and OPTIONS are omitted
// deliberately: frameworks synthesise them, so reporting them as declared
// endpoints would inflate an API surface with routes nobody wrote.
var httpMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
}

// Extract finds every route in one file.
//
// Takes the source text rather than a syntax tree. That is a real trade and
// worth naming: a tree would be more precise, but it would need a per-language
// query set maintained against six grammars, and the constructs here are
// line-local and syntactically distinctive enough that a scan gets them right.
// The gate against false positives is that every pattern requires the
// framework's own spelling — an annotation, a router method call — not a bare
// string that looks like a path.
func Extract(path string, src []byte) []Route {
	// Play's routes file has no extension, so no language of its own.
	if IsPlayRoutesFile(path) {
		return withPath(extractPlay(path, strings.Split(string(src), "\n")))
	}
	// Swift has no other route extractor here, and no languageOf entry.
	if strings.HasSuffix(path, ".swift") {
		return withPath(extractVapor(strings.Split(string(src), "\n")))
	}
	lang := languageOf(path)
	if lang == "" {
		return nil
	}
	lines := strings.Split(string(src), "\n")

	// Protocols that ride on any of the languages below: GraphQL resolvers,
	// WebSocket endpoints and MCP tools are routes as well.
	extra := extractGraphQLResolvers(lang, lines)
	extra = append(extra, extractWebSocketRoutes(lang, lines)...)
	extra = append(extra, extractMCPTools(lang, lines)...)

	switch lang {
	case "java":
		routes := append(extractSpring(lines), extractJAXRS(lines)...)
		routes = append(routes, extractMicronaut(lines)...)
		if strings.HasSuffix(path, ".kt") || strings.HasSuffix(path, ".kts") {
			// Kotlin rides the JVM annotation extractors and adds the Ktor
			// routing DSL, which only Kotlin spells.
			routes = append(routes, extractKtor(lines)...)
		}
		return withPath(append(routes, extra...))
	case "go":
		return withPath(append(extractGo(lines), extra...))
	case "python":
		routes := extractPython(lines)
		if isDjangoURLConf(path) {
			routes = append(routes, extractDjango(lines)...)
			routes = append(routes, extractDRF(lines)...)
		}
		return withPath(append(routes, extra...))
	case "csharp":
		return withPath(append(extractCSharpMinimal(lines), extractAspNetMVC(lines)...))
	case "rust":
		return withPath(extractRust(lines))
	case "proto":
		return withPath(extractProto(lines))
	case "ruby":
		if isRailsRoutesFile(path) {
			return withPath(extractRails(lines))
		}
		return withPath(append(extractSinatra(lines), extractGrape(lines)...))
	case "php":
		var routes []Route
		if isLaravelRoutesFile(path) {
			routes = extractLaravel(path, lines)
		}
		return withPath(append(routes, extractSymfony(lines)...))
	case "elixir":
		if isPhoenixRouterFile(path) {
			return withPath(extractPhoenix(lines))
		}
	case "js":
		var routes []Route
		if hono := extractHono(lines); hono != nil {
			// A Hono app shares Express's call shapes; its routes are labelled
			// Hono, not reported twice.
			routes = append(hono, extractNest(lines)...)
		} else if koa := extractKoa(lines); koa != nil {
			// Koa routers share Express's call shapes too; labelled Koa and
			// prefixed by the router, not reported twice.
			routes = append(koa, extractNest(lines)...)
		} else {
			routes = append(extractExpress(lines), extractNest(lines)...)
		}
		routes = append(routes, extractFastify(lines)...)
		routes = append(routes, extractHapi(lines)...)
		routes = append(routes, extractNodeHTTP(lines)...)
		routes = append(routes, extractExpo(path, lines)...)
		routes = append(routes, extra...)
		routes = append(routes, extractNext(path, lines)...)
		routes = append(routes, extractFSConv(path, lines)...)
		return withPath(append(routes, extractTRPC(lines)...))
	}
	return nil
}

// ---------------------------------------------------------------- Next.js

var (
	// nextVerbFunc and nextVerbConst read the App Router's exports: one
	// function per HTTP verb, named exactly as the verb.
	nextVerbFunc  = relazy.New(`^export\s+(?:async\s+)?function\s+(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\b`)
	nextVerbConst = relazy.New(`^export\s+(?:const|let)\s+(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s*=`)
	// nextDefault is the Pages Router's handler: a default export, named or not.
	nextDefault   = relazy.New(`^export\s+default\s+(?:async\s+)?(?:function\s*(\w*)|(\w+))`)
	nextRouteFile = relazy.New(`^route\.(?:ts|tsx|js|jsx|mjs)$`)
	nextPagesFile = relazy.New(`\.(?:ts|tsx|js|jsx|mjs)$`)
)

// extractNext reads routes Next.js declares by file location rather than by a
// call: app/**/route.ts (App Router) and pages/api/** (Pages Router). The path
// comes from the directories, so a file outside those trees yields nothing.
func extractNext(path string, lines []string) []Route {
	segs := strings.Split(strings.ReplaceAll(path, `\`, "/"), "/")
	base := segs[len(segs)-1]

	if nextRouteFile.MatchString(base) {
		app := lastIndexOf(segs[:len(segs)-1], "app")
		if app < 0 {
			return nil
		}
		urlPath := nextURL(segs[app+1 : len(segs)-1])
		var out []Route
		for i, l := range lines {
			t := strings.TrimSpace(l)
			m := nextVerbFunc.FindStringSubmatch(t)
			if m == nil {
				m = nextVerbConst.FindStringSubmatch(t)
			}
			if m == nil {
				continue
			}
			out = append(out, Route{Method: m[1], Path: urlPath, Handler: m[1],
				Framework: FrameworkNext, Line: i + 1, Confidence: model.ConfidenceHigh})
		}
		return out
	}

	pages := lastIndexOf(segs[:len(segs)-1], "pages")
	if pages < 0 || pages+1 >= len(segs)-1 || segs[pages+1] != "api" || !nextPagesFile.MatchString(base) {
		return nil
	}
	name := nextPagesFile.ReplaceAllString(base, "")
	dirs := append([]string{}, segs[pages+1:len(segs)-1]...)
	if name != "index" {
		dirs = append(dirs, name)
	}
	urlPath := nextURL(dirs)
	for i, l := range lines {
		if m := nextDefault.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			handler := m[1] + m[2]
			if handler == "" {
				handler = "default"
			}
			// The Pages Router hands every verb to the one handler, which
			// branches on req.method itself: ANY is the fact, as for Django.
			return []Route{{Method: "", Path: urlPath, Handler: handler,
				Framework: FrameworkNext, Line: i + 1, Confidence: model.ConfidenceHigh}}
		}
	}
	return nil
}

// nextURL turns Next.js directory segments into a route path: route groups
// "(shop)" and parallel slots "@modal" add nothing, "[id]" is a parameter and
// "[...slug]" / "[[...slug]]" a catch-all.
func nextURL(dirs []string) string {
	var parts []string
	for _, d := range dirs {
		switch {
		case d == "" || strings.HasPrefix(d, "(") && strings.HasSuffix(d, ")") || strings.HasPrefix(d, "@"):
			continue
		case strings.HasPrefix(d, "[[...") && strings.HasSuffix(d, "]]"):
			parts = append(parts, "{"+strings.TrimSuffix(strings.TrimPrefix(d, "[[..."), "]]")+"*}")
		case strings.HasPrefix(d, "[...") && strings.HasSuffix(d, "]"):
			parts = append(parts, "{"+strings.TrimSuffix(strings.TrimPrefix(d, "[..."), "]")+"*}")
		case strings.HasPrefix(d, "[") && strings.HasSuffix(d, "]"):
			parts = append(parts, "{"+strings.TrimSuffix(strings.TrimPrefix(d, "["), "]")+"}")
		default:
			parts = append(parts, d)
		}
	}
	return "/" + strings.Join(parts, "/")
}

func lastIndexOf(segs []string, want string) int {
	for i := len(segs) - 1; i >= 0; i-- {
		if segs[i] == want {
			return i
		}
	}
	return -1
}

// withPath is the single exit filter: a route with no path is dropped.
//
// Every framework here registers on a path, and none of them accepts an empty
// one — `app.get("", h)` and `mux.HandleFunc("", h)` are refused at run time by
// Express and net/http respectively, so a route with an empty path is a route
// that CANNOT EXIST. It reaches the extractors anyway, from a call whose first
// argument is built at run time (`app.get(prefix + "/x", h)` scans as `""` once
// the literal is empty) and from source that never compiled.
//
// Reporting one puts a row in an API surface report that names no endpoint,
// which is the fabricated-route failure this package is built to avoid — and it
// renders as the bare "GET " in a ticket, where a reader cannot even tell what
// was meant. Filtering at one place rather than in four extractors is what stops
// the next framework added here from forgetting the rule.
func withPath(routes []Route) []Route {
	kept := routes[:0]
	for _, r := range routes {
		if r.Path == "" {
			continue
		}
		kept = append(kept, r)
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func joinRoutePath(prefix, subpath string) string {
	prefix = strings.TrimSpace(prefix)
	subpath = strings.TrimSpace(subpath)
	if prefix == "" {
		if !strings.HasPrefix(subpath, "/") && subpath != "" {
			return "/" + subpath
		}
		return subpath
	}
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	prefix = strings.TrimSuffix(prefix, "/")
	if subpath == "" || subpath == "/" {
		return prefix
	}
	if !strings.HasPrefix(subpath, "/") {
		subpath = "/" + subpath
	}
	res := prefix + subpath
	if res == "" {
		return "/"
	}
	return res
}

func languageOf(path string) string {
	switch {
	case strings.HasSuffix(path, ".java"):
		return "java"
	case strings.HasSuffix(path, ".kt"), strings.HasSuffix(path, ".kts"):
		// Kotlin shares Spring's annotations with Java; only the handler
		// declaration differs (see kotlinFunDecl).
		return "java"
	case strings.HasSuffix(path, ".go"):
		return "go"
	case strings.HasSuffix(path, ".py"):
		return "python"
	case strings.HasSuffix(path, ".cs"):
		return "csharp"
	case strings.HasSuffix(path, ".rs"):
		return "rust"
	case strings.HasSuffix(path, ".rb"):
		return "ruby"
	case strings.HasSuffix(path, ".php"):
		return "php"
	case strings.HasSuffix(path, ".ex"), strings.HasSuffix(path, ".exs"):
		return "elixir"
	case strings.HasSuffix(path, ".proto"):
		return "proto"
	case strings.HasSuffix(path, ".graphql"), strings.HasSuffix(path, ".gql"):
		return "graphql"
	case strings.HasSuffix(path, ".ts"), strings.HasSuffix(path, ".js"),
		strings.HasSuffix(path, ".tsx"), strings.HasSuffix(path, ".jsx"),
		strings.HasSuffix(path, ".mjs"), strings.HasSuffix(path, ".cjs"),
		strings.HasSuffix(path, ".mts"), strings.HasSuffix(path, ".cts"),
		// Single-file components. The <script> block is ordinary JS or TS, and
		// the line-oriented scan this package uses reads it perfectly well —
		// the template and style blocks contain none of the patterns it looks
		// for, so scanning the whole file costs a few lines and risks nothing.
		strings.HasSuffix(path, ".vue"), strings.HasSuffix(path, ".svelte"),
		strings.HasSuffix(path, ".astro"):
		return "js"
	}
	return ""
}

// ---------------------------------------------------------------- Spring

var (
	springClassStart = relazy.New(`@RequestMapping\b`)
	// @RequestMapping("/payment") or @RequestMapping(value = "/payment", method = RequestMethod.POST)
	springClassMapping = relazy.New(`@RequestMapping\s*\(([^)]*)\)`)
	springVerbStart    = relazy.New(`@(Get|Post|Put|Patch|Delete|Request)Mapping\b`)
	// @GetMapping("/callback"), @PostMapping(value = "/callback")
	springVerbMapping = relazy.New(`@(Get|Post|Put|Patch|Delete|Request)Mapping\s*(?:\(([^)]*)\))?`)
	// The method declaration following an annotation. The access modifier is
	// optional: a package-private handler (`String get(...)`, no modifier) is
	// as much a Spring handler as a public one, and requiring the modifier
	// reported it with no handler. `?` is in the type class for
	// `ResponseEntity<?>`.
	javaMethodDecl = relazy.New(`^\s*(?:(?:public|protected|private)\s+)?[\w<>\[\],.?\s]+\s+(\w+)\s*\(`)
	quotedString   = relazy.New(`"([^"]*)"`)
	springMethodIn = relazy.New(`RequestMethod\.(\w+)`)
	// springPathAttr is a mapping's path when it is named: path = "/x",
	// value = "/x", or the first of an array, value = {"/x", "/y"}.
	springPathAttr = relazy.New(`\b(?:path|value)\s*=\s*[{\[]?\s*"([^"]*)"`)
	// kotlinFunDecl is a Kotlin handler declaration: modifiers, `fun`, optional
	// type parameters and extension receiver, then the name.
	kotlinFunDecl = relazy.New(`^\s*(?:(?:public|private|protected|internal|suspend|override|open|inline)\s+)*fun\s+(?:<[^>]*>\s*)?(?:[\w.<>?]+\.)?(\w+)\s*\(`)
	// javaTypeDecl is a class-like declaration, the point where a class-level
	// mapping takes effect and a previous class's ends.
	javaTypeDecl = relazy.New(`(?:^|\s)(?:class|interface|enum|record)\s+[A-Za-z_$]`)
)

// springPath reads the path a mapping's arguments state: the named path= or
// value= attribute, else the positional argument. The first quoted string is
// not it — `(produces = "application/json", value = "/x")` begins with a media
// type — and an argument list with no path (`(produces = "...")`, a constant)
// maps the class's own path, which is "".
func springPath(args string) string {
	if m := springPathAttr.FindStringSubmatch(args); m != nil {
		return m[1]
	}
	positional := strings.TrimLeft(strings.TrimSpace(args), "{[ \t\r\n")
	if strings.HasPrefix(positional, `"`) {
		return firstQuoted(positional)
	}
	return ""
}

// javaBraceDelta is how much a line changes the brace depth, braces inside
// string literals and after a line comment aside.
func javaBraceDelta(line string) int {
	d, inString := 0, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case inString && c == '\\':
			i++
		case c == '"':
			inString = !inString
		case inString:
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			return d
		case c == '{':
			d++
		case c == '}':
			d--
		}
	}
	return d
}

// extractSpring reads Spring MVC annotations.
//
// The class-level @RequestMapping is a prefix for every method in the class, so
// it is tracked and prepended. Missing that would report `/callback` for a
// controller whose real route is `/payment/callback` — a route that does not
// exist, which is the failure this package is built to avoid.
func extractSpring(lines []string) []Route {
	// A @FeignClient interface's mappings are the requests it sends
	// (extractFeign reads them as client calls), not routes this service
	// answers.
	if feignClientAnno.MatchString(strings.Join(lines, "\n")) {
		return nil
	}
	var out []Route
	// classPrefix is the mapping of the class the scan is in; pending is a
	// class-level mapping read but whose class is not declared yet. They are
	// two because a file can hold several classes: the prefix is replaced at
	// each top-level class declaration, so a second controller's mapping is
	// its own prefix and not a method route under the first's.
	var classPrefix, pending string
	havePending := false
	depth := 0

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		atTopLevel := depth == 0
		depth += javaBraceDelta(line)

		if javaTypeDecl.MatchString(trimmed) && !strings.HasPrefix(trimmed, "@") {
			// A nested class (a request DTO inside the controller) without a
			// mapping of its own leaves the outer class's prefix in force.
			switch {
			case havePending:
				classPrefix = pending
			case atTopLevel:
				classPrefix = ""
			}
			pending, havePending = "", false
		}

		// A class-level mapping is one that precedes a class declaration: the
		// next non-blank, non-annotation line declares a class.
		if springClassStart.MatchString(trimmed) {
			fullText, endLine := readBalancedParen(lines, i, 15)
			if declaresClassSoon(lines, endLine) {
				if m := springClassMapping.FindStringSubmatch(fullText); m != nil {
					pending, havePending = springPath(m[1]), true
					continue
				}
			}
		}

		sm := springVerbStart.FindStringSubmatch(trimmed)
		if sm == nil {
			continue
		}

		fullText := trimmed
		endLine := i
		if strings.Contains(trimmed, "(") {
			fullText, endLine = readBalancedParen(lines, i, 15)
		}

		m := springVerbMapping.FindStringSubmatch(fullText)
		if m == nil {
			continue
		}
		verb := strings.ToUpper(m[1])
		args := m[2]

		method := verb
		if verb == "REQUEST" {
			// @RequestMapping on a method: the verb is in method=, or absent.
			method = ""
			if mm := springMethodIn.FindStringSubmatch(args); mm != nil {
				method = strings.ToUpper(mm[1])
			}
		}
		if method != "" && !httpMethods[method] {
			continue
		}

		r := Route{
			Method:     method,
			Path:       joinPath(classPrefix, springPath(args)),
			Framework:  FrameworkSpring,
			Line:       i + 1,
			Confidence: model.ConfidenceHigh,
		}
		r.Handler = handlerAfter(lines, endLine, kotlinFunDecl)
		if r.Handler == "" {
			r.Handler = handlerAfter(lines, endLine, javaMethodDecl)
		}
		out = append(out, r)
	}
	return out
}

// declaresClassSoon reports whether a class declaration follows within a few
// lines, which is what distinguishes a class-level annotation from a
// method-level one when both spell themselves @RequestMapping.
func declaresClassSoon(lines []string, from int) bool {
	for i := from + 1; i < len(lines) && i < from+6; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "@") || strings.HasPrefix(t, "//") {
			continue
		}
		return strings.Contains(t, "class ") || strings.Contains(t, "interface ")
	}
	return false
}

// ---------------------------------------------------------------- Go

var (
	// http.HandleFunc("/path", handler) / mux.HandleFunc("/path", handler)
	goHandleFunc = relazy.New(`\.\s*(HandleFunc|Handle)\s*\(\s*"([^"]*)"\s*,\s*&?([\w.]+(?:\{\}\.\w+)?)?`)
	// Go 1.22 ServeMux patterns carry the method in the pattern itself:
	// mux.HandleFunc("GET /api/health", h). The optional host and the path
	// follow the method, separated by a space.
	goPatternMethod = relazy.New(`^([A-Z]+)\s+(\S*)$`)
	// r.Get("/path", handler) — chi, gin, echo, fiber all share this shape.
	goRouterVerb = relazy.New(`(?:^|[^\w.])(\w+)\s*\.\s*(Get|Post|Put|Patch|Delete|GET|POST|PUT|PATCH|DELETE)\s*\(\s*"([^"]*)"\s*,\s*&?([\w.]+(?:\{\}\.\w+)?)?`)
	// mux.Handle("/path", ...).Methods("POST") — gorilla/mux.
	goMuxMethods = relazy.New(`\.Methods\s*\(\s*("[A-Za-z]+"(?:\s*,\s*"[A-Za-z]+")*)\s*\)`)
	// r.Use(middleware1, middleware2)
	goRouterUse = relazy.New(`(?:^|[^\w.])(\w+)\s*\.\s*Use\s*\(\s*([^)]+)\)`)
)

// goClientReceivers are receivers whose Get/Post/... are outbound HTTP calls:
// net/http's package functions and the common client libraries' defaults.
var goClientReceivers = map[string]bool{
	"http": true, "resty": true, "req": true, "grequests": true, "fasthttp": true,
}

func extractGo(lines []string) []Route {
	var out []Route
	routerMiddlewares := make(map[string][]string)
	// Which router each registration is on, and the prefix that router
	// carries within its function: groups (r.Group("/v1")), gorilla
	// subrouters, and chi Route closures, whose parameter shadows the outer
	// router's name. Prefixes a router gets from ANOTHER function are added
	// by the pass that sees the whole run (pipeline.MountGoRouters).
	sites := GoRouters([]byte(strings.Join(lines, "\n"))).Routes
	// The function each registration sits in. Two mount functions in one
	// file (MountWhatsApp, MountEmail) commonly declare the same "GET /";
	// naming the function as the route's router keeps them two endpoints
	// instead of one swallowing the other.
	owners := enclosingNames("go", lines)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}

		if um := goRouterUse.FindStringSubmatch(trimmed); um != nil {
			rName := um[1]
			for _, part := range strings.Split(um[2], ",") {
				id := lastIdent(strings.TrimSpace(part))
				if id != "" {
					routerMiddlewares[rName] = append(routerMiddlewares[rName], id)
				}
			}
			continue
		}

		// Every registration on the line: echo's `e.GET(..); e.DELETE(..)`
		// is two routes.
		registered := false
		for _, m := range goRouterVerb.FindAllStringSubmatch(trimmed, -1) {
			verb := strings.ToUpper(m[2])
			routePath := m[3]
			if !httpMethods[verb] || goClientReceivers[m[1]] || strings.Contains(routePath, "://") {
				// http.Get("http://...") and client.Post(url) are outbound
				// calls, not routes: a route is a path, never a URL.
				continue
			}
			if site, ok := sites[i+1]; ok {
				switch {
				case site.Var.Prefix != "":
					routePath = joinRoutePath(site.Var.Prefix, routePath)
				case routePath == "":
					// rg.POST("", h): the root of the group this router is.
					// The pattern only matches a literal, so an empty one was
					// written, not built at run time (which withPath guards
					// against); the prefix it is served under comes from the
					// function that hands the router over.
					routePath = "/"
				}
			}
			var mws []string
			if active, ok := routerMiddlewares[m[1]]; ok {
				mws = append([]string{}, active...)
			}
			recv, sel := goHandlerReceiver(lines, i, m[4])
			out = append(out, Route{
				Method: verb, Path: routePath, Handler: lastIdent(m[4]),
				HandlerRecv: recv, HandlerSelector: sel,
				Middlewares: mws,
				Framework:   FrameworkGoChi, Line: i + 1,
				Confidence: model.ConfidenceHigh,
				Router:     owners[i],
			})
			registered = true
		}
		if registered {
			continue
		}

		if m := goHandleFunc.FindStringSubmatch(trimmed); m != nil {
			recv, sel := goHandlerReceiver(lines, i, m[3])
			r := Route{
				Path: m[2], Handler: lastIdent(m[3]),
				HandlerRecv: recv, HandlerSelector: sel,
				Framework: FrameworkGoHTTP, Line: i + 1,
				Confidence: model.ConfidenceHigh,
				Router:     owners[i],
			}
			if pm := goPatternMethod.FindStringSubmatch(m[2]); pm != nil {
				// A verb this package does not report means the registration is
				// not one of the endpoints it claims to cover (same rule as the
				// gorilla .Methods gate below), so it is skipped, not widened.
				if !httpMethods[pm[1]] {
					continue
				}
				r.Method, r.Path = pm[1], pm[2]
			}
			// gorilla/mux chains .Methods("POST") onto the registration.
			//
			// The verb is gated the same way every other framework's is. Without
			// the gate this was the one path where an arbitrary uppercase string
			// became an HTTP method: `.Methods("HEAD")` reported a synthesised
			// verb that httpMethods exists to keep out, and a line reading
			// `.Methods("A")` put `A /x` in an API surface report. A restriction
			// to verbs this package does not report means the registration is not
			// one of the endpoints it claims to cover, so it is skipped outright
			// rather than reported as answering every method.
			//
			// .Methods("GET", "PUT") restricts it to each verb named: one
			// route per verb.
			if mm := goMuxMethods.FindStringSubmatch(trimmed); mm != nil {
				var verbs []string
				for _, q := range quotedString.FindAllStringSubmatch(mm[1], -1) {
					verbs = append(verbs, strings.ToUpper(q[1]))
				}
				ok := len(verbs) > 0
				for _, v := range verbs {
					ok = ok && httpMethods[v]
				}
				if !ok {
					continue
				}
				for _, v := range verbs {
					rv := r
					rv.Method = v
					out = append(out, rv)
				}
				continue
			}
			out = append(out, r)
		}
	}
	return out
}

// ---------------------------------------------------------------- Python

var (
	// @app.get("/path"), @router.post("/path"), @app.route("/path", methods=["POST"])
	pyDecoratorStart  = relazy.New(`^@\s*([\w.]+)\.\s*(get|post|put|patch|delete|route|api_route)\s*\(`)
	pyRouterDecl      = relazy.New(`\b(\w+)\s*=\s*(?:fastapi\.)?APIRouter\([^)]*\bprefix\s*=\s*['"]([^'"]*)['"]`)
	pyBlueprintDecl   = relazy.New(`\b(\w+)\s*=\s*(?:flask\.)?Blueprint\([^)]*\burl_prefix\s*=\s*['"]([^'"]*)['"]`)
	pyRouterCallStart = relazy.New(`\b(?:APIRouter|Blueprint|include_router|register_blueprint|mount)\s*\(`)
	pyIncludeRouter   = relazy.New(`\b(\w+)\.(?:include_router|register_blueprint)\(\s*(\w+)[^)]*\b(?:url_)?prefix\s*=\s*['"]([^'"]*)['"]`)
	// methods= takes any iterable: a list, a tuple (`('POST',)`) or a set.
	pyMethodsArg = relazy.New(`methods\s*=\s*(?:\[([^\]]*)\]|\(([^)]*)\)|\{([^}]*)\})`)
	pyFuncDecl   = relazy.New(`^\s*(?:async\s+)?def\s+(\w+)\s*\(`)
	pyDepends    = relazy.New(`Depends\(\s*([\w.]+)\s*\)`)
	// Python spells a string with either quote, and Flask code commonly uses
	// single ones: @app.route('/x') was read as having no path at all.
	pyQuoted = relazy.New(`"([^"]*)"|'([^']*)'`)
)

// pyFirstQuoted returns the first string literal in s, in either quote.
func pyFirstQuoted(s string) (string, bool) {
	m := pyQuoted.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	if strings.HasPrefix(m[0], `"`) {
		return m[1], true
	}
	return m[2], true
}

// pyRouterPrefixes is the prefix every router variable in one file carries:
// its own APIRouter(prefix=) or Blueprint(url_prefix=), and the prefix of any
// include_router or register_blueprint in the same file that mounts it.
// pyAppMount is `app.mount("/p", child)` with the child a variable: a
// StaticFiles(...) or other application built in place is not a router of
// this file, and a path that does not start with "/" (a requests session's
// `mount("https://", adapter)`) is not a route prefix.
var pyAppMount = relazy.New(`^(\w+)\.mount\s*\(\s*(?:path\s*=\s*)?["'](/[^"']*)["']\s*,\s*(?:app\s*=\s*)?([A-Za-z_][\w.]*)\s*[,)]`)

func pyRouterPrefixes(lines []string) map[string]string {
	routerPrefixes := make(map[string]string)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		// APIRouter(\n    prefix="/x",\n) and include_router(\n child,\n
		// prefix="/x",\n): the arguments are read to the closing parenthesis.
		if pyRouterCallStart.MatchString(t) && strings.Count(t, "(") > strings.Count(t, ")") {
			t, _ = readBalancedParen(lines, i, 25)
		}
		if rm := pyRouterDecl.FindStringSubmatch(t); rm != nil {
			routerPrefixes[rm[1]] = joinRoutePath(routerPrefixes[rm[1]], rm[2])
		}
		if rm := pyBlueprintDecl.FindStringSubmatch(t); rm != nil {
			routerPrefixes[rm[1]] = joinRoutePath(routerPrefixes[rm[1]], rm[2])
		}
		if im := pyIncludeRouter.FindStringSubmatch(t); im != nil {
			parent := im[1]
			child := im[2]
			pfx := im[3]
			routerPrefixes[child] = joinRoutePath(joinRoutePath(routerPrefixes[parent], pfx), routerPrefixes[child])
		}
		if im := pyAppMount.FindStringSubmatch(t); im != nil {
			// app.mount("/subapi", subapi): a FastAPI or Starlette
			// sub-application serves its routes below the path.
			parent, pfx, child := im[1], im[2], im[3]
			routerPrefixes[child] = joinRoutePath(joinRoutePath(routerPrefixes[parent], pfx), routerPrefixes[child])
		}
	}
	return routerPrefixes
}

// pyMethodsList returns the items of a methods= argument, whichever kind of
// iterable spells it.
func pyMethodsList(s string) (string, bool) {
	mm := pyMethodsArg.FindStringSubmatch(s)
	if mm == nil {
		return "", false
	}
	return mm[1] + mm[2] + mm[3], true
}

func extractPython(lines []string) []Route {
	return extractPythonWith(pyCodeLines(lines), nil)
}

// ExtractPythonWithTables extracts a Python file's routes with tables the file
// reads from other modules bound: extra maps a table's name as the file
// writes it (`DATA_SETS`, `registry.DATA_SETS`) to its literal text.
func ExtractPythonWithTables(src []byte, extra map[string]string) []Route {
	return withPath(extractPythonWith(pyCodeLines(strings.Split(string(src), "\n")), extra))
}

func extractPythonWith(code []string, extra map[string]string) []Route {
	prefixes := pyRouterPrefixes(code)
	consts := pyStringConsts(code)
	tables := pyLiteralTables(code)
	for name, expr := range extra {
		if t, ok := parsePyTable(expr); ok {
			tables[name] = t
		}
	}
	helpers := pyRouteHelpers(code, consts, tables)

	// A loop over a literal table that declares routes in its own body reads
	// that body once per row, with the row's values in scope.
	type tableLoop struct {
		f    pyFor
		rows []map[string]string
	}
	var loops []tableLoop
	for _, f := range pyModuleFors(code) {
		if !pyDeclaresRoutes(code[f.start:f.end]) {
			continue
		}
		if rows, ok := pyLoopBindings(f, tables); ok {
			loops = append(loops, tableLoop{f, rows})
		}
	}

	// A helper called with literal arguments declares its routes once per
	// call, with the arguments in scope; its body is not also read as written,
	// which would report the template "/{kind}/summary" beside the real paths.
	skip := func(i int) bool {
		for _, h := range helpers {
			if i >= h.start && i < h.end {
				return true
			}
		}
		for _, l := range loops {
			if i >= l.f.start && i < l.f.end {
				return true
			}
		}
		return false
	}
	out := pyScanRoutes(code, 0, len(code), consts, prefixes, skip)
	for _, h := range helpers {
		for _, call := range h.calls {
			out = append(out, pyScanRoutes(code, h.start, h.end, pyMergeNames(consts, call), prefixes, nil)...)
		}
	}
	for _, l := range loops {
		for _, row := range l.rows {
			out = append(out, pyScanRoutes(code, l.f.start, l.f.end, pyMergeNames(consts, row), prefixes, nil)...)
		}
	}
	// A router local to a function (a factory's `router`) is not the module's
	// `router`, nor another factory's: name it by its function, as
	// PythonRouters' Receivers do.
	recv := map[int]string{}
	for _, r := range out {
		recv[r.Line] = r.Router
	}
	pyScopedReceivers(code, pyModuleDefs(code), recv)
	for k := range out {
		out[k].Router = recv[out[k].Line]
	}
	return out
}

func pyMergeNames(base, over map[string]string) map[string]string {
	names := make(map[string]string, len(base)+len(over))
	for k, v := range base {
		names[k] = v
	}
	for k, v := range over {
		names[k] = v
	}
	return names
}

// pyScanRoutes reads the route decorators and add_api_route calls of
// code[from:to], resolving paths against names.
func pyScanRoutes(code []string, from, to int, names, routerPrefixes map[string]string, skip func(int) bool) []Route {
	var out []Route
	for i := from; i < to; i++ {
		if skip != nil && skip(i) {
			continue
		}
		trimmed := strings.TrimSpace(code[i])
		if m := pyAddAPIRoute.FindStringSubmatch(trimmed); m != nil {
			out = append(out, pyAddAPIRouteAt(code, i, m[1], names, routerPrefixes)...)
			continue
		}
		m := pyDecoratorStart.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		receiver := m[1]
		verb := strings.ToUpper(m[2])
		framework := FrameworkFastAPI

		fullDec, endLine := readBalancedParen(code, i, 25)

		routePath, dynamic, resolved := pyPathArg(pyCallArgs(fullDec), names)
		hasQuoted := resolved
		if !resolved {
			routePath, hasQuoted = pyFirstQuoted(fullDec)
		}
		// @router.get("") is the router's own root: FastAPI serves it at the
		// prefix the router is mounted under, with no trailing slash. Dropped
		// for having no path, every list-and-create pair written that way went
		// missing once its router was mounted from another file.
		if routePath == "" && (resolved || pyEmptyPathArg(fullDec)) {
			routePath = "/"
		}
		if pfx, ok := routerPrefixes[receiver]; ok && pfx != "" {
			routePath = joinRoutePath(pfx, routePath)
		} else if routePath == "" && !hasQuoted {
			continue
		}
		if routePath == "" {
			continue
		}
		confidence := model.ConfidenceHigh
		if dynamic {
			confidence = model.ConfidenceMedium
		}
		runtime := dynamic && pyInDefOrFor(code, i)

		handler := pyHandlerAfter(code, endLine)

		var mws []string
		for _, dm := range pyDepends.FindAllStringSubmatch(fullDec, -1) {
			if id := lastIdent(dm[1]); id != "" {
				mws = append(mws, id)
			}
		}

		if verb == "ROUTE" || verb == "API_ROUTE" {
			// Flask spells the verb in methods=[...]; without it the route
			// answers GET only, which is Flask's documented default and a fact
			// rather than a guess. FastAPI's api_route takes the same argument
			// and has the same default.
			if verb == "ROUTE" {
				framework = FrameworkFlask
			}
			verb = "GET"
			if list, ok := pyMethodsList(fullDec); ok {
				for _, v := range strings.Split(list, ",") {
					v = strings.ToUpper(strings.Trim(strings.TrimSpace(v), `"'`))
					if httpMethods[v] {
						out = append(out, Route{
							Method: v, Path: routePath, Framework: framework,
							Line: i + 1, Confidence: confidence, Dynamic: dynamic,
							Handler:     handler,
							Middlewares: mws,
							Router:      receiver, Runtime: runtime,
						})
					}
				}
				continue
			}
		}
		if !httpMethods[verb] {
			continue
		}
		out = append(out, Route{
			Method: verb, Path: routePath, Framework: framework,
			Line: i + 1, Confidence: confidence, Dynamic: dynamic,
			Handler:     handler,
			Middlewares: mws,
			Router:      receiver, Runtime: runtime,
		})
	}
	return out
}

// pyAddAPIRouteAt reads `router.add_api_route(path, endpoint, methods=[...])`,
// FastAPI's imperative form of a route decorator. Without methods= it answers
// GET, as the decorator form does.
func pyAddAPIRouteAt(code []string, i int, receiver string, names, routerPrefixes map[string]string) []Route {
	call, _ := readBalancedParen(code, i, 25)
	args := pyCallArgs(call)
	routePath, dynamic, ok := pyPathArg(args, names)
	if !ok {
		return nil
	}
	if routePath == "" {
		routePath = "/"
	}
	if pfx := routerPrefixes[receiver]; pfx != "" {
		routePath = joinRoutePath(pfx, routePath)
	}
	handler := ""
	pos := 0
	for _, a := range args {
		if k, v, isKw := pyKeywordArg(a); isKw {
			if k == "endpoint" && pyIdent.MatchString(lastIdent(v)) {
				handler = lastIdent(v)
			}
			continue
		}
		if pos == 1 && expressIdent.MatchString(a) {
			handler = lastIdent(a)
			// for path, handler in ROUTES: the name a row binds.
			if id, ok := names[pyIdentKey(a)]; ok {
				handler = lastIdent(id)
			}
		}
		pos++
	}
	confidence := model.ConfidenceHigh
	if dynamic {
		confidence = model.ConfidenceMedium
	}
	methods := []string{"GET"}
	if list, ok := pyMethodsList(call); ok {
		methods = nil
		for _, v := range splitTopLevelArgs(list + ")") {
			// methods=[method] in a loop over (method, path, handler) rows.
			if s, dyn, ok := pyStringExpr(v, names); ok && !dyn {
				v = s
			}
			if v = strings.ToUpper(strings.Trim(strings.TrimSpace(v), `"'`)); httpMethods[v] {
				methods = append(methods, v)
			}
		}
	}
	var out []Route
	for _, m := range methods {
		out = append(out, Route{
			Method: m, Path: routePath, Framework: FrameworkFastAPI,
			Line: i + 1, Confidence: confidence, Dynamic: dynamic,
			Handler: handler, Router: receiver,
			Runtime: dynamic && pyInDefOrFor(code, i),
		})
	}
	return out
}

// pyEmptyPathArg reports whether a route decorator's first argument is the
// empty string literal: @router.get("") or @router.post(”, ...).
func pyEmptyPathArg(dec string) bool {
	_, args, ok := strings.Cut(dec, "(")
	if !ok {
		return false
	}
	args = strings.TrimSpace(args)
	return strings.HasPrefix(args, `""`) || strings.HasPrefix(args, `''`)
}

func pyHandlerAfter(lines []string, from int) string {
	inDec := false
	for i := from + 1; i < len(lines) && i < from+25; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if inDec {
			if strings.Contains(t, ")") {
				inDec = false
			}
			continue
		}
		if strings.HasPrefix(t, "@") {
			if strings.Contains(t, "(") && !strings.Contains(t, ")") {
				inDec = true
			}
			continue
		}
		if m := pyFuncDecl.FindStringSubmatch(lines[i]); m != nil {
			return m[1]
		}
		return ""
	}
	return ""
}

// ---------------------------------------------------------------- Django

var (
	// path("users/<int:id>/", views.user_detail, name="x")
	// re_path(r"^legacy/$", views.legacy)
	// path("x/", csrf_exempt(views.f)) — decorators wrap the view in the
	// urlconf itself (csrf_exempt, login_required, cache_page(60)(...)), so the
	// second group must capture through any nesting of call-wrappers rather
	// than stopping at the first identifier.
	// url(r"^users/?$", views.f) is the regex spelling every Django before
	// 2.0 used (django.conf.urls.url), and re_path's ancestor.
	djangoCallStart = relazy.New(`^(?:(?:re_)?path|url)\s*\(`)
	djangoPath      = relazy.New(`^((?:re_)?path|url)\s*\(\s*r?["']([^"']*)["']\s*,\s*((?:\w+(?:\([^()]*\))?\s*\(\s*)*[\w.]+)`)
	// djangoInner picks out the innermost dotted name at the end of a
	// (possibly decorator-wrapped) second argument, e.g. "views.f" out of
	// "csrf_exempt(views.f" or "cache_page(60)(views.f".
	djangoInner = relazy.New(`([\w.]+)\s*$`)
)

// isDjangoURLConf: Django registers routes in a module conventionally named
// urls.py. `path` is also pathlib's constructor and an ordinary word, so the
// extractor runs only where Django itself looks.
// IsDjangoURLConf reports whether a file is a Django urlconf: urls.py, or a
// module named *_urls.py.
func IsDjangoURLConf(p string) bool { return isDjangoURLConf(p) }

func isDjangoURLConf(p string) bool {
	base := p
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		base = p[i+1:]
	}
	return base == "urls.py" || strings.HasSuffix(base, "_urls.py")
}

// extractDjango reads urlpatterns entries.
//
// Django routes carry no verb — the view dispatches on request.method — so
// Method is empty and the route renders as ANY, which is a fact. The path is
// reported relative to the enclosing include(): a urls.py mounted at "api/"
// by another module declares "users/" and serves "/api/users/", and the
// mount is not visible from this file. That is a partially-known route, and
// the package's rule for those is to report the literal part at reduced
// confidence rather than invent the prefix or drop the route.
//
// include() entries are mounts, not routes, and are skipped. So is
// admin.site.urls: the raw second argument ends in ".urls", the same mount
// shape as include(), and it names no single handler either.
func extractDjango(lines []string) []Route {
	var out []Route
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if djangoCallStart.MatchString(trimmed) {
			// An entry written over several lines, the view on the next.
			trimmed, _ = readBalancedParen(lines, i, 10)
		}
		m := djangoPath.FindStringSubmatch(trimmed)
		if m == nil || strings.HasPrefix(m[3], "include") || strings.HasSuffix(m[3], ".urls") {
			continue
		}
		p := djangoRoutePath(m[2], m[1] != "path")
		// Unwrap call-wrapping decorators before naming the handler: the
		// innermost dotted name is the view, and the wrapper around it
		// (csrf_exempt, login_required, cache_page(60)) is not the endpoint's
		// handler — naming it would be exactly the invented-handler failure
		// this package's own rule for handlerAfter refuses to commit.
		inner := m[3]
		if im := djangoInner.FindStringSubmatch(inner); im != nil {
			inner = im[1]
		}
		handler := strings.TrimSuffix(inner, ".as_view")
		out = append(out, Route{
			Method:     "",
			Path:       "/" + strings.TrimPrefix(p, "/"),
			Handler:    lastIdent(handler),
			Framework:  FrameworkDjango,
			Line:       i + 1,
			Confidence: model.ConfidenceMedium,
		})
	}
	return out
}

// djangoNamedGroup is a regex route's named parameter, (?P<slug>[-\w]+).
var djangoNamedGroup = relazy.New(`\(\?P<(\w+)>(?:[^()]|\([^()]*\))*\)`)

// djangoRoutePath reads the path of a urlconf entry. A regex route (url(),
// re_path()) is anchored (^, $), may end in an optional slash (/?), and names
// its parameters with (?P<name>...): the URL is users/login, and
// profiles/{username}.
func djangoRoutePath(p string, regex bool) string {
	p = strings.TrimSuffix(strings.TrimPrefix(p, "^"), "$")
	if regex {
		p = strings.TrimSuffix(p, "/?")
		p = djangoNamedGroup.ReplaceAllString(p, "{$1}")
	}
	return p
}

// ---------------------------------------------------------------- Express

var (
	expressRouteStart = relazy.New(`\b([a-zA-Z_$][\w$]*)\s*\.\s*(get|post|put|patch|delete|all)\s*\(`)
	expressPath       = relazy.New(`\b[a-zA-Z_$][\w$]*\s*\.\s*(?:get|post|put|patch|delete|all)\s*\(\s*['"` + "`" + `]([^'"` + "`" + `]*)['"` + "`" + `]\s*,`)
	expressIdent      = relazy.New(`^[a-zA-Z_$][\w.$]*$`)
	expressUse        = relazy.New(`\b([a-zA-Z_$][\w$]*)\s*\.\s*use\s*\(\s*(?:['"` + "`" + `][^'"` + "`" + `]*['"` + "`" + `]\s*,\s*)?([a-zA-Z_$][\w$]*)\s*\)`)
)

var expressNoiseReceivers = map[string]bool{
	"console": true, "res": true, "req": true, "logger": true,
	"Math": true, "JSON": true, "Object": true, "Array": true,
	"Promise": true, "window": true, "document": true, "process": true,
}

// expressClientReceivers are HTTP client objects: axios.post('/api/x', body)
// is a request this code sends, not a route it serves. `this.http.get(...)`
// (Angular's HttpClient) reads as receiver "http".
var expressClientReceivers = map[string]bool{
	"axios": true, "http": true, "https": true, "got": true, "superagent": true,
	"request": true, "ky": true, "fetch": true, "$http": true, "httpClient": true,
	"HttpClient": true, "needle": true, "undici": true,
}

// expressClientDecl finds a variable bound to an HTTP client instance:
// `const api = axios.create(...)`, `const c = got.extend(...)`.
var expressClientDecl = relazy.New(`\b([a-zA-Z_$][\w$]*)\s*=\s*(?:await\s+)?(?:axios|got|ky|superagent)\s*\.\s*(?:create|extend|agent)\s*\(`)

func extractExpress(lines []string) []Route {
	var out []Route
	// Mounts within the file, with any middleware between the path and the
	// router: app.use('/api', auth, api).
	src := strings.Join(lines, "\n")
	mountPrefixes := ExpressRouters([]byte(src)).Prefixes
	var appMiddlewares []string
	clients := map[string]bool{}
	for _, m := range expressClientDecl.FindAllStringSubmatch(src, -1) {
		clients[m[1]] = true
	}

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		if um := expressUse.FindStringSubmatch(trimmed); um != nil {
			mw := um[2]
			if mw != "" && !expressNoiseReceivers[mw] && expressIdent.MatchString(mw) {
				appMiddlewares = append(appMiddlewares, lastIdent(mw))
			}
		}
		sm := expressRouteStart.FindStringSubmatch(trimmed)
		if sm == nil {
			continue
		}
		receiver := sm[1]
		if expressNoiseReceivers[receiver] || expressClientReceivers[receiver] || clients[receiver] {
			continue
		}
		verb := strings.ToUpper(sm[2])
		if verb == "ALL" {
			verb = "" // every method; reported as ANY
		} else if !httpMethods[verb] {
			continue
		}

		fullCall, _ := readBalancedParen(lines, i, 25)
		pm := expressPath.FindStringSubmatch(fullCall)
		if pm == nil {
			continue
		}
		path := pm[1]
		if strings.Contains(path, "://") {
			continue // a URL is something this code requests, never a route it serves
		}
		if pfx, ok := mountPrefixes[receiver]; ok && pfx != "" {
			path = joinRoutePath(pfx, path)
		}
		handler, routeMws := expressHandlerAndMiddlewares(fullCall[len(pm[0]):])
		mws := append(append([]string{}, appMiddlewares...), routeMws...)

		out = append(out, Route{
			Method: verb, Path: path, Handler: handler,
			Middlewares: mws,
			Framework:   FrameworkExpress, Line: i + 1,
			Confidence: model.ConfidenceHigh,
		})
	}
	return out
}

func expressHandlerAndMiddlewares(rest string) (string, []string) {
	rest = strings.TrimSpace(rest)
	if idx := strings.LastIndex(rest, ")"); idx >= 0 {
		rest = rest[:idx]
	}
	parts := strings.Split(rest, ",")
	var idents []string
	for _, p := range parts {
		part := strings.TrimSpace(p)
		if part != "" && expressIdent.MatchString(part) {
			idents = append(idents, lastIdent(part))
		}
	}
	if len(idents) == 0 {
		return "", nil
	}
	handler := idents[len(idents)-1]
	var mws []string
	if len(idents) > 1 {
		mws = idents[:len(idents)-1]
	}
	return handler, mws
}

// ---------------------------------------------------------------- NestJS

var (
	// @Controller('users') / @Controller() / @Controller({ path: 'users' }) /
	// @Controller({ version: '1' }). The argument is mandatory: an
	// @Controller(...) whose shape is not one of these is left to
	// nestControllerAny below rather than matched here with an empty capture.
	nestController = relazy.New(`^@Controller\s*\(\s*(?:['"` + "`" + `]([^'"` + "`" + `]*)['"` + "`" + `]|\{[^}]*path\s*:\s*['"` + "`" + `]([^'"` + "`" + `]*)['"` + "`" + `]|\{[^}]*\}|\))`)
	// nestControllerAny matches any @Controller( call, including the shapes
	// nestController does not read (an array of prefixes, an object wrapped
	// across lines). It exists only to detect that miss.
	nestControllerAny = relazy.New(`^@Controller\s*\(`)
	nestVerbStart     = relazy.New(`^@(Get|Post|Put|Patch|Delete|All)\b`)
	// @Get(':id') / @Post() / @Delete('x') / @All(). The argument is
	// mandatory, same reasoning as nestController: a shape this does not
	// read (an array, a template expression) simply does not match, and the
	// decorator is skipped rather than reported at a guessed path.
	nestVerb = relazy.New(`^@(Get|Post|Put|Patch|Delete|All)\s*\(\s*(?:['"` + "`" + `]([^'"` + "`" + `]*)['"` + "`" + `]|\))`)
	// The method declared under the decorator: `async findOne(`, `remove(`.
	tsMethodDecl = relazy.New(`^\s*(?:public\s+|private\s+|protected\s+)?(?:async\s+)?(\w+)\s*\(`)
	// A class declaration, which is what a pending @Controller attaches to.
	tsClassDecl = relazy.New(`^(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\b`)
)

// nestHandlerAfter finds the method a verb decorator applies to, stepping over
// the other decorators stacked between them — including ones whose arguments
// span lines.
//
// handlerAfter skips lines that BEGIN with `@` and stops at the first other
// non-declaration line. Under a Swagger-annotated controller the line after
// `@ApiResponse({` is `status: 200,`, which is neither, so the scan gave up and
// the handler was "" on exactly the controllers people document most
// carefully; worse, `@UseGuards(` followed by `AuthGuard('jwt'),` matched the
// method pattern and named a guard as the handler. So a decorator's open
// brackets are counted, and every line until they close is part of the
// decorator, whatever it looks like.
func nestHandlerAfter(lines []string, from int) string {
	depth := 0
	for i := from + 1; i < len(lines) && i < from+40; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "//") {
			continue
		}
		if depth > 0 {
			depth += bracketDelta(t)
			continue
		}
		if strings.HasPrefix(t, "@") {
			depth = bracketDelta(t)
			continue
		}
		if m := tsMethodDecl.FindStringSubmatch(lines[i]); m != nil {
			return m[1]
		}
		// Something that is neither a decorator nor a declaration: the verb
		// was not attached to what this scan expected, and naming the wrong
		// method would be worse than naming none.
		return ""
	}
	return ""
}

// bracketDelta is the net count of brackets opened on one line, so a
// decorator's argument list can be followed across the lines it spans.
// Strings are not lexed: a bracket inside a quoted description will skew the
// count, and the consequence is a lost handler on that route, never a wrong
// one, because an unbalanced count only ever makes the scan wait longer.
func bracketDelta(s string) int {
	n := 0
	for _, r := range s {
		switch r {
		case '(', '[', '{':
			n++
		case ')', ']', '}':
			n--
		}
	}
	return n
}

// extractNest reads @Controller and the verb decorators beneath it.
//
// The class prefix is composed the way Spring's is, and for the same reason:
// `@Get(':id')` in a controller mounted at 'users' is `/users/:id`, and
// reporting `/:id` names a route that does not exist. A verb decorator with
// no @Controller in scope is not a route at all. A global prefix set with
// app.setGlobalPrefix is in another file (the bootstrap), so it is composed
// by the pass that sees the whole run (pipeline.nestGlobalPrefixes).
func extractNest(lines []string) []Route {
	var out []Route
	prefix := ""
	// @Controller decorates the NEXT class and only that one. `pending` is
	// set by the decorator and consumed by the class declaration that
	// follows; a class declared without a pending @Controller ends the
	// previous controller's scope, so a verb-named decorator inside a helper
	// class later in the file cannot borrow the prefix above it.
	pending := false
	inController := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "@Controller") {
			if m := nestController.FindStringSubmatch(trimmed); m != nil {
				prefix = m[1]
				if prefix == "" {
					prefix = m[2]
				}
				pending = true
				continue
			}
			// Multi-line string argument: @Controller(\n 'users'\n)
			if strings.Contains(trimmed, "(") && !strings.Contains(trimmed, "{") && !strings.Contains(trimmed, "[") {
				fullDec, _ := readBalancedParen(lines, i, 10)
				if m := nestController.FindStringSubmatch(fullDec); m != nil {
					prefix = m[1]
					if prefix == "" {
						prefix = m[2]
					}
					pending = true
					continue
				}
			}
			if nestControllerAny.MatchString(trimmed) {
				pending = false
				inController = false
				continue
			}
		}
		if tsClassDecl.MatchString(trimmed) {
			inController, pending = pending, false
			continue
		}
		if !inController {
			continue
		}
		if !nestVerbStart.MatchString(trimmed) {
			continue
		}
		fullDec := trimmed
		endLine := i
		if strings.Contains(trimmed, "(") {
			fullDec, endLine = readBalancedParen(lines, i, 15)
		}
		m := nestVerb.FindStringSubmatch(strings.TrimSpace(fullDec))
		if m == nil {
			// A verb decorator whose argument this scan does not read (an
			// array, a template expression) is skipped the same way: no
			// match, no guessed route.
			continue
		}
		verb := strings.ToUpper(m[1])
		if verb == "ALL" {
			verb = ""
		} else if !httpMethods[verb] {
			continue
		}
		// The handler is usually the declaration on a following line, but a
		// decorator and its method can share one line (`@Get('x') x() {}`).
		// Try the rest of this line first; only fall back to scanning ahead
		// when nothing follows the decorator's own closing paren.
		handler := ""
		if endLine == i {
			rest := strings.TrimLeft(trimmed[len(m[0]):], ") \t")
			if mm := tsMethodDecl.FindStringSubmatch(rest); mm != nil {
				handler = mm[1]
			}
		}
		if handler == "" {
			handler = nestHandlerAfter(lines, endLine)
		}
		out = append(out, Route{
			Method:     verb,
			Path:       joinPath(prefix, m[2]),
			Handler:    handler,
			Framework:  FrameworkNest,
			Line:       i + 1,
			Confidence: model.ConfidenceHigh,
		})
	}
	return out
}

// ---------------------------------------------------------------- helpers

// handlerAfter finds the function or method declared just below an annotation
// or decorator, which is the handler it applies to.
func handlerAfter(lines []string, from int, decl *relazy.Regexp) string {
	for i := from + 1; i < len(lines) && i < from+8; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "@") || strings.HasPrefix(t, "//") ||
			strings.HasPrefix(t, "#") {
			continue
		}
		if m := decl.FindStringSubmatch(lines[i]); m != nil {
			return m[1]
		}
		// A non-blank, non-annotation line that is not a declaration means the
		// annotation was not attached to what we expected. Returning "" is
		// right: an endpoint whose handler is unknown is still a real endpoint,
		// and naming the wrong function would be worse than naming none.
		return ""
	}
	return ""
}

func firstQuoted(s string) string {
	if m := quotedString.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// joinPath composes a class-level prefix with a method-level path, without
// producing the double slashes that make two spellings of one route.
func joinPath(prefix, path string) string {
	prefix = strings.TrimSuffix(prefix, "/")
	switch {
	case prefix == "" && path == "":
		return "/"
	case prefix == "":
		return ensureLeadingSlash(path)
	case path == "":
		return ensureLeadingSlash(prefix)
	}
	return ensureLeadingSlash(prefix) + ensureLeadingSlash(path)
}

func ensureLeadingSlash(s string) string {
	if s == "" || strings.HasPrefix(s, "/") {
		return s
	}
	return "/" + s
}

// goHandlerReceiver says which type a handler written as `value.Method` is a
// method of, and whether it is written that way at all.
//
//	Health{}.Serve        -> Health
//	capture.Serve         -> CaptureHandler, from `capture := &CaptureHandler{`
//	s.handle (in a method of Server) -> Server
//	handlers.Create       -> "" and selector: `handlers` is a package or a value
//	                         the file does not show the type of
//	createHandler         -> "" and not a selector: a plain function name
//
// Only what the file itself says is used: a constructor's result type, or a
// value passed in, is not guessed.
func goHandlerReceiver(lines []string, at int, expr string) (recv string, selector bool) {
	expr = strings.TrimSpace(expr)
	if m := goHandlerLiteral.FindStringSubmatch(expr); m != nil {
		return lastIdent(m[1]), true
	}
	m := goHandlerSelector.FindStringSubmatch(expr)
	if m == nil {
		return "", false
	}
	name := m[1]
	for j := at; j >= 0 && j < len(lines); j-- {
		for _, d := range goValueDecl.Re().FindAllStringSubmatch(lines[j], -1) {
			for k := 1; k+1 < len(d); k += 2 {
				if d[k] == name && d[k+1] != "" {
					return lastIdent(d[k+1]), true
				}
			}
		}
		if goFuncLine.Re().MatchString(lines[j]) {
			for _, g := range goParenGroup.Re().FindAllStringSubmatch(lines[j], -1) {
				for _, pm := range goParamPair.Re().FindAllStringSubmatch(g[1], -1) {
					if pm[1] == name {
						return lastIdent(pm[2]), true
					}
				}
			}
		}
	}
	return "", true
}

var (
	goHandlerLiteral  = relazy.New(`^([\w.]+)\{\}\.\w+$`)
	goHandlerSelector = relazy.New(`^(\w+)\.\w+$`)
	// `x := &T{`, `x := T{`, `var x T`, `x := new(T)`, `x := pkg.NewT(...)`: the value's type as the
	// file writes it (the last by the constructor convention; a wrong guess only fails to bind,
	// because T then has no such method).
	goValueDecl = relazy.New(`\b(\w+)\s*:?=\s*&?([A-Za-z_][\w.]*)\s*\{|\bvar\s+(\w+)\s+\*?([A-Za-z_][\w.]*)\b|\b(\w+)\s*:?=\s*new\(\s*([\w.]+)\s*\)|\b(\w+)(?:\s*,\s*\w+)*\s*:?=\s*(?:[\w.]+\.)?New([A-Z]\w*)\s*\(`)
	// A func header's parameter list or receiver: `func (s *Server) ...`, `func(w, r, h *Health)`.
	goFuncLine   = relazy.New(`^\s*func\b`)
	goParenGroup = relazy.New(`\(([^()]*)\)`)
	goParamPair  = relazy.New(`(\w+)\s+\*?([A-Za-z_][\w.]*)`)
)

// lastIdent reduces `pkg.Handler` or `h.ServeHTTP` to the final identifier,
// which is what matches a symbol name in the index.
func lastIdent(s string) string {
	if s == "" {
		return ""
	}
	if i := strings.LastIndex(s, "."); i >= 0 {
		return s[i+1:]
	}
	return s
}

// readBalancedParen reads lines starting at from until all opened parentheses '('
// are balanced by ')', or until maxLookahead lines have been consumed.
// It returns the combined text and the 0-based index of the line where the
// parentheses closed (or from if none were opened or lookahead was reached).
func readBalancedParen(lines []string, from int, maxLookahead int) (string, int) {
	if from < 0 || from >= len(lines) {
		return "", from
	}
	var b strings.Builder
	depth := 0
	opened := false
	endLine := from
	limit := from + maxLookahead
	if limit > len(lines) {
		limit = len(lines)
	}
	for j := from; j < limit; j++ {
		line := lines[j]
		if j == from {
			line = strings.TrimSpace(line)
		}
		b.WriteString(line)
		b.WriteString(" ")
		for _, r := range line {
			switch r {
			case '(':
				depth++
				opened = true
			case ')':
				depth--
			}
		}
		if opened && depth <= 0 {
			endLine = j
			break
		}
	}
	return b.String(), endLine
}

// ---------------------------------------------------------------- C# Minimal APIs

var (
	csharpGroupDecl = relazy.New(`\b(?:var|RouteGroupBuilder)\s+(\w+)\s*=\s*(\w+)\.MapGroup\s*\(\s*"([^"]*)"\s*\)`)
	csharpMapVerb   = relazy.New(`\b(\w+)\s*\.\s*Map(Get|Post|Put|Patch|Delete)\s*\(\s*"([^"]*)"\s*(?:,\s*([\w.]+))?`)
)

func extractCSharpMinimal(lines []string) []Route {
	var out []Route
	groupPrefixes := make(map[string]string)

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if gm := csharpGroupDecl.FindStringSubmatch(trimmed); gm != nil {
			varName := gm[1]
			parentVar := gm[2]
			prefix := gm[3]
			parentPrefix := groupPrefixes[parentVar]
			groupPrefixes[varName] = joinRoutePath(parentPrefix, prefix)
			continue
		}
		if m := csharpMapVerb.FindStringSubmatch(trimmed); m != nil {
			varName := m[1]
			verb := strings.ToUpper(m[2])
			routePath := m[3]
			if pfx, ok := groupPrefixes[varName]; ok && pfx != "" {
				routePath = joinRoutePath(pfx, routePath)
			}
			handler := lastIdent(m[4])
			out = append(out, Route{
				Method:     verb,
				Path:       routePath,
				Handler:    handler,
				Framework:  FrameworkCSharpMinimal,
				Line:       i + 1,
				Confidence: model.ConfidenceHigh,
			})
		}
	}
	return out
}

// ---------------------------------------------------------------- Rust (Actix & Axum)

var (
	// rustAttr reads `#[get("/x")]` and its path-qualified spellings
	// (`#[actix_web::get("/x")]`, `#[rocket::get("/x")]`); group 1 is the
	// qualifier, if any.
	rustActixAttr = relazy.New(`^#\[\s*((?:\w+::)*)(get|post|put|patch|delete)\s*\(\s*"([^"]*)"`)
	rustUseRocket = relazy.New(`^\s*(?:pub\s+)?use\s+(?:::)?rocket\b|^\s*#\[macro_use\]\s*extern\s+crate\s+rocket\b`)
	rustUseActix  = relazy.New(`^\s*(?:pub\s+)?use\s+(?:::)?actix_web\b`)
	rustAxumRoute = relazy.New(`\.route\s*\(\s*"([^"]*)"\s*,\s*`)
	rustAxumVerb  = relazy.New(`(get|post|put|patch|delete)\s*\(\s*(\w+)`)
	rustFnDecl    = relazy.New(`(?:pub\s+)?(?:async\s+)?fn\s+(\w+)\s*\(`)
)

func extractRust(lines []string) []Route {
	var out []Route
	// The bare `#[get("/x")]` is Rocket's and Actix's alike: the file's `use`
	// lines say which crate brought the macro in.
	rocket, actix := false, false
	for _, l := range lines {
		rocket = rocket || rustUseRocket.MatchString(l)
		actix = actix || rustUseActix.MatchString(l)
	}
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		// Actix and Rocket macro attribute: #[get("/path")]
		if m := rustActixAttr.FindStringSubmatch(trimmed); m != nil {
			verb := strings.ToUpper(m[2])
			routePath := m[3]
			handler := rustHandlerAfter(lines, i)
			fw := FrameworkRustActix
			switch {
			case strings.HasPrefix(m[1], "rocket::"):
				fw = FrameworkRustRocket
			case strings.HasPrefix(m[1], "actix_web::"):
			case m[1] != "":
				continue // some other crate's macro
			case rocket && !actix:
				fw = FrameworkRustRocket
			}
			out = append(out, Route{
				Method:     verb,
				Path:       routePath,
				Handler:    handler,
				Framework:  fw,
				Line:       i + 1,
				Confidence: model.ConfidenceHigh,
			})
			continue
		}
		// Axum route: .route("/path", get(handler).post(handler2)). Each
		// .route( on the line is read to its own closing paren: one-line
		// chains `.route("/a", get(a)).route("/b", post(b))` are two routes,
		// and reading the line whole gave /a both handlers.
		for _, loc := range rustAxumRoute.FindAllStringSubmatchIndex(trimmed, -1) {
			routePath := trimmed[loc[2]:loc[3]]
			var rest strings.Builder
			rest.WriteString(trimmed[loc[0]:])
			for j := i + 1; j < len(lines) && j < i+10; j++ {
				rest.WriteString(" ")
				rest.WriteString(lines[j])
			}
			call := balancedSegment(rest.String())
			for _, vm := range rustAxumVerb.FindAllStringSubmatch(call, -1) {
				out = append(out, Route{
					Method:     strings.ToUpper(vm[1]),
					Path:       routePath,
					Handler:    vm[2],
					Framework:  FrameworkRustAxum,
					Line:       i + 1,
					Confidence: model.ConfidenceHigh,
				})
			}
		}
	}
	return out
}

// balancedSegment returns s up to and including the paren that closes its
// first '(', skipping parens inside string literals; all of s when it never
// closes.
func balancedSegment(s string) string {
	depth := 0
	var quote rune
	escaped := false
	for i, r := range s {
		switch {
		case quote != 0:
			switch {
			case escaped:
				escaped = false
			case r == '\\':
				escaped = true
			case r == quote:
				quote = 0
			}
		case r == '"':
			quote = r
		case r == '(':
			depth++
		case r == ')':
			depth--
			if depth == 0 {
				return s[:i+1]
			}
		}
	}
	return s
}

func rustHandlerAfter(lines []string, from int) string {
	for i := from + 1; i < len(lines) && i < from+10; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") {
			continue
		}
		if m := rustFnDecl.FindStringSubmatch(t); m != nil {
			return m[1]
		}
	}
	return ""
}
