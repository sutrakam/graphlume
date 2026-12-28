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
	"sort"
	"strconv"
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

	// Client-side routers: their routes are pages (UIRouteMethod), not HTTP.
	FrameworkVueRouter       Framework = "vue-router"
	FrameworkAngularRouter   Framework = "angular-router"
	FrameworkReactRouter     Framework = "react-router"
	FrameworkReactNavigation Framework = "react-navigation"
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
	// Unresolved says which part of the route the source states and this
	// package could not read (one of the Unread*Doc notes), "" when all of it
	// was. An unread stretch of the path is written as UnreadPart, so a
	// shortened path is never presented as the whole one.
	Unresolved string
	// InlineStart and InlineEnd are the 1-based lines of a handler written as
	// a function literal in the route call itself (an arrow function, a
	// lambda, a closure, a trailing block). Such a handler has no name; the
	// analysis gives it a symbol of its own spanning these lines, so what the
	// literal calls and reads is attributed to the route's handler and not to
	// the enclosing function. Zero when the handler is named.
	InlineStart, InlineEnd int
	// InlineStartCol and InlineEndCol are the literal's 0-based byte columns
	// on those lines, the end one past its last byte, so its symbol holds the
	// literal and not the route call around it. Both zero when not known.
	InlineStartCol, InlineEndCol int
}

// InlineHandlerName is the name of the symbol that stands for a handler
// written as a function literal starting on a line.
func InlineHandlerName(line int) string {
	return "(inline handler line " + strconv.Itoa(line) + ")"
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
		FrameworkVueRouter, FrameworkAngularRouter, FrameworkReactRouter, FrameworkReactNavigation,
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
		FrameworkWebSocket:     {"java", "javascript", "kotlin", "python", "swift", "tsx", "typescript"},
		FrameworkMCP:           {"go", "javascript", "python", "tsx", "typescript"},
		// A router's table sits in a script; a .vue file's <script> block counts.
		FrameworkVueRouter:       {"javascript", "typescript", "vue"},
		FrameworkAngularRouter:   {"typescript"},
		FrameworkReactRouter:     js,
		FrameworkReactNavigation: js,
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
		routes = append(routes, extractSpringFunctions(lines, !strings.HasSuffix(path, ".java"))...)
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
		routes = append(routes, extractUIRoutes(path, string(src))...)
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
		app := nextAppRoot(segs[:len(segs)-1])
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

// nextAppRoot returns the index of the directory that is the app router's
// root: the outermost "app". A project whose root segment is itself called
// app (src/app/app/users) keeps the inner one as a URL segment.
func nextAppRoot(dirs []string) int {
	for i, d := range dirs {
		if d == "app" {
			return i
		}
	}
	return -1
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
		// An unread part is noted here for the same reason: no extractor can
		// write one and forget to say so.
		if r.Unresolved == "" && strings.Contains(r.Path, UnreadPart) {
			r.Unresolved = UnreadPrefixDoc
		}
		if r.Unresolved != "" && r.Confidence == model.ConfidenceHigh {
			r.Confidence = model.ConfidenceMedium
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
	if len(prefix)+len(subpath) > maxRoutePath {
		return "/" + UnreadPart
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
	springVerbStart  = relazy.New(`@(Get|Post|Put|Patch|Delete|Request)Mapping\b\s*(\()?`)
	// The method declaration following an annotation. The access modifier is
	// optional: a package-private handler (`String get(...)`, no modifier) is
	// as much a Spring handler as a public one, and requiring the modifier
	// reported it with no handler. `?` is in the type class for
	// `ResponseEntity<?>`.
	javaMethodDecl = relazy.New(`^\s*(?:(?:public|protected|private)\s+)?[\w<>\[\],.?\s]+\s+(\w+)\s*\(`)
	quotedString   = relazy.New(`"([^"]*)"`)
	// springMethod is one item of method=: RequestMethod.PUT, or PUT through a
	// static import.
	springMethod = relazy.New(`^(?:[\w.]+\.)?(GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS|TRACE)$`)
	// kotlinFunDecl is a Kotlin handler declaration: modifiers, `fun`, optional
	// type parameters and extension receiver, then the name.
	kotlinFunDecl = relazy.New(`^\s*(?:(?:public|private|protected|internal|suspend|override|open|inline)\s+)*fun\s+(?:<[^>]*>\s*)?(?:[\w.<>?]+\.)?(\w+)\s*\(`)
	// javaTypeDecl is a class-like declaration, the point where a class-level
	// mapping takes effect and a previous class's ends.
	javaTypeDecl = relazy.New(`(?:^|\s)(?:class|interface|enum|record)\s+[A-Za-z_$]`)
)

// springArgs is the argument list of the mapping annotation that starts text,
// and none when the annotation is written without one.
func springArgs(text string) []string {
	loc := springVerbStart.FindStringSubmatchIndex(text)
	if loc == nil || loc[4] < 0 {
		return nil
	}
	return splitTopLevelArgs(text[loc[5]:])
}

// springPaths reads the paths a mapping's arguments state: the named path= or
// value= attribute, else the positional argument, each one path or an array.
// The first quoted string is not it: `(produces = "application/json", value =
// "/x")` begins with a media type. An argument list with no path maps the
// class's own path, which is "".
func springPaths(args []string, consts *constSet) []readPath {
	expr, ok := annotationArg(args, "path", "value")
	if !ok {
		return []readPath{{full: true}}
	}
	paths := consts.pathList(expr)
	for i, p := range paths {
		// "${api.base}/a" is filled in from configuration when it starts.
		if v := springPlaceholder.ReplaceAllString(p.val, UnreadPart); v != p.val {
			paths[i] = readPath{val: v}
		}
	}
	return paths
}

var springPlaceholder = relazy.New(`\$\{[^}]*\}`)

// springMethods reads a method-level @RequestMapping's verbs: "" for one that
// names none, which answers every method. A verb this package does not report
// is left out, and ok is false when that leaves nothing.
func springMethods(args []string) (verbs []string, read readPath, ok bool) {
	read.full = true
	expr := ""
	for _, a := range args {
		if k, v, named := pyKeywordArg(a); named && k == "method" {
			expr = v
		}
	}
	if expr == "" {
		return []string{""}, read, true
	}
	items, isList := listItems(expr)
	if !isList {
		items = []string{expr}
	}
	for _, it := range items {
		m := springMethod.FindStringSubmatch(strings.TrimSpace(it))
		if m == nil {
			return []string{""}, readPath{}, true
		}
		if httpMethods[m[1]] {
			verbs = append(verbs, m[1])
		}
	}
	return verbs, read, len(verbs) > 0 || len(items) == 0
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
	none := []readPath{{full: true}}
	classPrefix := none
	var pending []readPath
	consts := jvmConsts(lines)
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
			case pending != nil:
				classPrefix = pending
			case atTopLevel:
				classPrefix = none
			}
			pending = nil
		}

		// A class-level mapping is one that precedes a class declaration: the
		// next non-blank, non-annotation line declares a class.
		if springClassStart.MatchString(trimmed) {
			fullText, endLine := readBalancedParen(lines, i, 15)
			if declaresClassSoon(lines, endLine) {
				if args := springArgs(fullText); args != nil {
					pending = springPaths(args, consts())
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

		args := springArgs(fullText)
		verbs, readMethod := []string{strings.ToUpper(sm[1])}, readPath{full: true}
		if sm[1] == "Request" {
			// @RequestMapping on a method: the verbs are in method=, or absent.
			var ok bool
			if verbs, readMethod, ok = springMethods(args); !ok {
				continue
			}
		}
		handler := handlerAfter(lines, endLine, kotlinFunDecl)
		if handler == "" {
			handler = handlerAfter(lines, endLine, javaMethodDecl)
		}
		for _, prefix := range classPrefix {
			for _, p := range springPaths(args, consts()) {
				for _, verb := range verbs {
					out = append(out, Route{
						Method:     verb,
						Path:       joinPath(prefix.val, p.val),
						Handler:    handler,
						Framework:  FrameworkSpring,
						Line:       i + 1,
						Confidence: model.ConfidenceHigh,
						Unresolved: unreadNote(prefix, p, readMethod),
					})
				}
			}
		}
	}
	return out
}

// jvmConsts reads a Java or Kotlin file's constants when first asked: most
// mappings are literals. Kotlin's `const val` and Java's `final String` do not
// overlap, so the file's language is told by which of them it has.
func jvmConsts(lines []string) func() *constSet {
	var c *constSet
	return func() *constSet {
		if c == nil {
			src := strings.Join(lines, "\n")
			lang := scanJava
			if kotlinSource.MatchString(src) {
				lang = scanKotlin
			}
			c = readConsts(newCodeView(src, lang))
		}
		return c
	}
}

// kotlinSource tells Kotlin from Java by a function or value declaration.
var kotlinSource = relazy.New(`(?m)^\s*(?:[a-z]+\s+)*(?:fun|val)\s+\w`)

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
	// Go 1.22 ServeMux patterns carry the method in the pattern itself:
	// mux.HandleFunc("GET /api/health", h). The optional host and the path
	// follow the method, separated by a space.
	goPatternMethod = relazy.New(`^([A-Z]+)\s+(\S*)$`)
	// r.Get("/path", handler) — chi, gin, echo, fiber all share this shape.
	goRouterVerb = relazy.New(`(?:^|[^\w.])(\w+)\s*\.\s*(Get|Post|Put|Patch|Delete|GET|POST|PUT|PATCH|DELETE)\s*\(\s*"([^"]*)"\s*,\s*&?([\w.]+(?:\{\}\.\w+)?)?`)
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
	// Which router each registration is on, and the prefix that router
	// carries within its function: groups (r.Group("/v1")), gorilla
	// subrouters, and chi Route closures, whose parameter shadows the outer
	// router's name. Prefixes a router gets from ANOTHER function are added
	// by the pass that sees the whole run (pipeline.MountGoRouters).
	routers := goReceivers{}
	sites := walkGoRouterScopes(lines, routers.note(lines)).Routes
	// The function each registration sits in. Two mount functions in one
	// file (MountWhatsApp, MountEmail) commonly declare the same "GET /";
	// naming the function as the route's router keeps them two endpoints
	// instead of one swallowing the other.
	owners := enclosingNames("go", lines)
	registered := map[int]bool{}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}

		if goRouterUse.MatchString(trimmed) {
			continue
		}

		// Every registration on the line: echo's `e.GET(..); e.DELETE(..)`
		// is two routes.
		trimmed, withMws := goStripWith(trimmed)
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
			// Only r.With(mw) is the route's own: what r.Use attaches depends
			// on which router r is at that point (a chi Route closure shadows
			// it) and on the routes registered after it, which the route guard
			// pass reads from the router scopes (pipeline.LinkRouteGuards).
			mws := append([]string(nil), withMws...)
			recv, sel := goHandlerReceiver(lines, i, m[4])
			out = append(out, Route{
				Method: verb, Path: routePath, Handler: lastIdent(m[4]),
				HandlerRecv: recv, HandlerSelector: sel,
				Middlewares: mws,
				Framework:   FrameworkGoChi, Line: i + 1,
				Confidence: model.ConfidenceHigh,
				Router:     owners[i],
			})
			registered[i+1] = true
		}
	}
	out = append(goInlineHandlers(lines, out), goCallRoutes(lines, routers, registered, owners)...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out
}

// ---------------------------------------------------------------- Python

var (
	// @app.get("/path"), @router.post("/path"), @app.route("/path", methods=["POST"])
	pyDecoratorStart = relazy.New(`^@\s*([\w.]+)\.\s*(get|post|put|patch|delete|route|api_route)\s*\(`)
	pyRouterDecl     = relazy.New(`\b(\w+)\s*(?::\s*[\w.]+\s*)?=\s*(?:\w+\.)?(?:APIRouter|Blueprint)\(`)
	// pyAppDecl is every object whose decorators declare routes.
	pyAppDecl         = relazy.New(`(?m)^\s*(\w+)\s*(?::[^=\n]+)?=\s*(?:\w+\.)?(?:FastAPI|APIRouter|Flask|Blueprint|Quart|Starlette)\(`)
	pyRouterCallStart = relazy.New(`\b(?:APIRouter|Blueprint|include_router|register_blueprint|mount)\s*\(`)
	pyIncludeRouter   = relazy.New(`\b(\w+)\.(?:include_router|register_blueprint)\(\s*(\w+)`)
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
	p := readPyPrefixes(lines)
	out := make(map[string]string, len(p.file))
	for name, v := range p.file {
		out[name] = v
	}
	// A router built in a function, under its name when that says which.
	seen := map[string]string{}
	for _, l := range p.locals {
		for name, v := range l.prefixes {
			if old, dup := seen[name]; dup && old != v {
				v = UnreadPart
			}
			seen[name] = v
			if _, inFile := p.file[name]; !inFile {
				out[name] = v
			}
		}
	}
	return out
}

// pyPrefixes is the prefix of each router of a file. A function that builds
// its own `router` has its own entry: the name is shared with every other
// factory of the file, the prefix is not.
type pyPrefixes struct {
	file   map[string]string
	locals []pyLocalPrefixes
}

type pyLocalPrefixes struct {
	start, end int
	prefixes   map[string]string
}

// at is the prefix of the router a name stands for on a line (0-based).
func (p pyPrefixes) at(line int, name string) string {
	for _, l := range p.locals {
		if v, ok := l.prefixes[name]; ok && l.start <= line && line < l.end {
			return v
		}
	}
	return p.file[name]
}

func readPyPrefixes(lines []string) pyPrefixes {
	names := pyStringConsts(lines)
	out := pyPrefixes{file: map[string]string{}}
	rest := lines
	for _, d := range pyModuleDefs(lines) {
		body := lines[d.start:d.end]
		local := map[string]string{}
		for _, l := range body {
			if m := pyRouterDecl.FindStringSubmatch(l); m != nil {
				local[m[1]] = ""
			}
		}
		if len(local) == 0 {
			continue
		}
		defaults := map[string]string{}
		for _, param := range d.params {
			if v, ok := d.defaults[param]; ok {
				defaults[param] = v
			}
		}
		got := map[string]string{}
		// The defaults stand over the module's names for this function only.
		shadowed := map[string]string{}
		for k, val := range defaults {
			if old, ok := names[k]; ok {
				shadowed[k] = old
			}
			names[k] = val
		}
		pyReadPrefixes(body, names, got)
		for k := range defaults {
			delete(names, k)
		}
		for k, old := range shadowed {
			names[k] = old
		}
		for name := range local {
			local[name] = got[name]
		}
		out.locals = append(out.locals, pyLocalPrefixes{d.start, d.end, local})
		// What the function mounts of the module's own routers still counts.
		if &rest[0] == &lines[0] {
			rest = append([]string{}, lines...)
		}
		for i := d.start; i < d.end; i++ {
			if m := pyRouterDecl.FindStringSubmatch(lines[i]); m != nil {
				rest[i] = ""
			} else if m := pyIncludeRouter.FindStringSubmatch(lines[i]); m != nil {
				if _, own := local[m[2]]; own {
					rest[i] = ""
				}
			}
		}
	}
	pyReadPrefixes(rest, names, out.file)
	return out
}

// pyReadPrefixes adds the prefixes the declarations and mounts of some lines
// give, in the order they are written.
func pyReadPrefixes(lines []string, names, routerPrefixes map[string]string) {
	type mount struct {
		parent, prefix string
		replaces       bool // Flask's url_prefix= stands in for the blueprint's own
	}
	mounts := map[string][]mount{}
	var order []string
	add := func(child string, m mount) {
		if child == m.parent {
			return
		}
		if mounts[child] == nil {
			order = append(order, child)
		}
		mounts[child] = append(mounts[child], m)
	}
	defer func() {
		// A router carries the prefixes of what it is mounted on, wherever in
		// the file that is mounted in turn.
		full := map[string]string{}
		var resolve func(name string, depth int) string
		resolve = func(name string, depth int) string {
			if p, ok := full[name]; ok || depth > maxPathDepth {
				return p
			}
			own := routerPrefixes[name]
			got, seen := own, false
			for _, m := range mounts[name] {
				p := joinRoutePath(resolve(m.parent, depth+1), m.prefix)
				if !m.replaces {
					p = joinRoutePath(p, own)
				}
				if seen && p != got {
					got = joinRoutePath(UnreadPart, own) // served under each of them
					break
				}
				got, seen = p, true
			}
			full[name] = got
			return got
		}
		for _, child := range order {
			if p := resolve(child, 0); p != "" {
				defer func() { routerPrefixes[child] = p }()
			}
		}
	}()
	for i, l := range lines {
		t := strings.TrimSpace(l)
		// APIRouter(\n    prefix="/x",\n) and include_router(\n child,\n
		// prefix="/x",\n): the arguments are read to the closing parenthesis.
		if pyRouterCallStart.MatchString(t) && strings.Count(t, "(") > strings.Count(t, ")") {
			t, _ = readBalancedParen(lines, i, 25)
		}
		if rm := pyRouterDecl.FindStringSubmatchIndex(t); rm != nil {
			if pfx, ok := pyPrefixArg(t[rm[1]-1:], names); ok {
				name := t[rm[2]:rm[3]]
				routerPrefixes[name] = joinRoutePath(routerPrefixes[name], pfx)
			}
		}
		if im := pyIncludeRouter.FindStringSubmatchIndex(t); im != nil {
			// A dotted child is a router of another file.
			if !strings.HasPrefix(t[im[1]:], ".") && !strings.HasPrefix(t[im[1]:], "(") {
				pfx, given := pyPrefixArg(t[im[0]:], names)
				add(t[im[4]:im[5]], mount{t[im[2]:im[3]], pfx, given && strings.Contains(t[im[0]:im[1]], "register_blueprint")})
			}
		}
		if im := pyAppMount.FindStringSubmatch(t); im != nil {
			// app.mount("/subapi", subapi): a FastAPI or Starlette
			// sub-application serves its routes below the path.
			add(im[3], mount{parent: im[1], prefix: im[2]})
		}
	}
}

// pyPrefixArg is the prefix= or url_prefix= of a call, evaluated against
// names. A part that is not known (`prefix=settings.API`) is UnreadPart: left
// out, the routes would be reported at a path the application does not serve.
func pyPrefixArg(call string, names map[string]string) (string, bool) {
	for _, a := range pyCallArgs(call) {
		k, v, named := pyKeywordArg(a)
		if !named || k != "prefix" && k != "url_prefix" {
			continue
		}
		if v == "None" {
			return "", false
		}
		p := pyReadPath(v, names)
		return p.val, true
	}
	return "", false
}

// pyReadPath is evalPath for Python's strings.
func pyReadPath(expr string, names map[string]string) readPath {
	out := readPath{full: true}
	for _, part := range splitPyConcat(expr) {
		v, dynamic, ok := pyStringAtom(part, names)
		switch {
		case !ok:
			v = UnreadPart
		case dynamic:
			v = pyPlaceholder.ReplaceAllString(v, UnreadPart)
		}
		out.full = out.full && ok && !dynamic
		if len(out.val)+len(v) > maxRoutePath {
			return readPath{val: UnreadPart}
		}
		out.val += v
	}
	return out
}

var pyPlaceholder = relazy.New(`\{[^{}]*\}`)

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
	prefixes := readPyPrefixes(code)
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
func pyScanRoutes(code []string, from, to int, names map[string]string, routerPrefixes pyPrefixes, skip func(int) bool) []Route {
	var out []Route
	routers := map[string]bool{}
	for _, l := range code {
		if m := pyAppDecl.FindStringSubmatch(l); m != nil {
			routers[m[1]] = true
		}
	}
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
		unresolved := ""
		if !resolved {
			routePath, hasQuoted = pyFirstQuoted(fullDec)
			// A path that is there and not known (`@app.get(PATHS.one,
			// tags=["users"])`): the first string of the call is some other
			// argument, not the path.
			if expr, ok := pyPathExpr(pyCallArgs(fullDec)); ok && (hasQuoted || routers[receiver]) {
				routePath, hasQuoted, unresolved = ensureLeadingSlash(pyReadPath(expr, names).val), true, UnreadPathDoc
			}
		}
		// @router.get("") is the router's own root: FastAPI serves it at the
		// prefix the router is mounted under, with no trailing slash. Dropped
		// for having no path, every list-and-create pair written that way went
		// missing once its router was mounted from another file.
		if routePath == "" && (resolved || pyEmptyPathArg(fullDec)) {
			routePath = "/"
		}
		if pfx := routerPrefixes.at(i, receiver); pfx != "" {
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
		if dynamic && !runtime {
			// Its placeholder is kept in the path as written; RuntimeRouteDoc
			// says so for the ones a loop or a function fills in.
			unresolved = UnreadPathDoc
		}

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
							Unresolved: unresolved,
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
			Unresolved: unresolved,
		})
	}
	return out
}

// pyAddAPIRouteAt reads `router.add_api_route(path, endpoint, methods=[...])`,
// FastAPI's imperative form of a route decorator. Without methods= it answers
// GET, as the decorator form does.
func pyAddAPIRouteAt(code []string, i int, receiver string, names map[string]string, routerPrefixes pyPrefixes) []Route {
	call, _ := readBalancedParen(code, i, 25)
	args := pyCallArgs(call)
	kind := pyAddKind.FindStringSubmatch(call)[1]
	routePath, dynamic, ok := pyPathArg(args, names)
	unresolved := ""
	if !ok {
		expr, has := pyPathExpr(args)
		if !has || pyInDefOrFor(code, i) {
			return nil // a helper's parameter: what it is called with is not known
		}
		routePath, unresolved = ensureLeadingSlash(pyReadPath(expr, names).val), UnreadPathDoc
	}
	if routePath == "" {
		routePath = "/"
	}
	if pfx := routerPrefixes.at(i, receiver); pfx != "" {
		routePath = joinRoutePath(pfx, routePath)
	}
	handler, view := "", ""
	pos := 0
	// Flask's second argument is the endpoint's name, its third the view.
	handlerKey, handlerPos := "endpoint", 1
	framework := FrameworkFastAPI
	if kind == "add_url_rule" {
		handlerKey, handlerPos, framework = "view_func", 2, FrameworkFlask
	}
	for _, a := range args {
		if k, v, isKw := pyKeywordArg(a); isKw {
			if k == handlerKey {
				view = v
				if pyIdent.MatchString(lastIdent(v)) {
					handler = lastIdent(v)
				}
			}
			continue
		}
		if pos == handlerPos {
			view = a
		}
		if pos == handlerPos && expressIdent.MatchString(a) {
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
	switch {
	case kind != "add_url_rule" && kind != "add_api_route":
		methods, framework = []string{"WS"}, FrameworkWebSocket
	case kind == "add_url_rule":
		if m := pyAsView.FindStringSubmatch(strings.TrimSpace(view)); m != nil {
			handler = ""
			if _, given := pyMethodsList(call); !given {
				if methods = pyViewMethods(code, m[1]); methods == nil {
					methods = []string{""} // a class of another file
					if unresolved == "" {
						unresolved = UnreadMethodDoc
					}
				}
			}
			if pyIdent.MatchString(m[1]) {
				handler = m[1]
			}
		}
	}
	var out []Route
	for _, m := range methods {
		out = append(out, Route{
			Method: m, Path: routePath, Framework: framework,
			Line: i + 1, Confidence: confidence, Dynamic: dynamic,
			Handler: handler, Router: receiver, Unresolved: unresolved,
			Runtime: dynamic && pyInDefOrFor(code, i),
		})
	}
	return out
}

// pyViewMethods is the verbs a Flask view class of the file answers: its
// methods attribute, else the verbs a MethodView defines. nil when the class,
// or a base of it, is not in the file.
func pyViewMethods(code []string, class string) []string {
	classes := pyClasses(code)
	var out []string
	seen := map[string]bool{}
	for depth := 0; depth < 8; depth++ {
		c, ok := classes[class]
		if !ok || seen[class] {
			return nil
		}
		seen[class] = true
		for j := c.Line; j < len(code) && (code[j] == "" || code[j][0] == ' ' || code[j][0] == '\t'); j++ {
			if m := pyMethodsAttr.FindStringSubmatch(code[j]); m != nil {
				var verbs []string
				for _, q := range pyQuoted.FindAllStringSubmatch(m[1], -1) {
					if v := strings.ToUpper(q[1] + q[2]); httpMethods[v] {
						verbs = append(verbs, v)
					}
				}
				return verbs
			}
		}
		for _, v := range pyViewVerbs {
			if verb := strings.ToUpper(v); c.Defined[v] && httpMethods[verb] && !seen[verb] {
				seen[verb] = true
				out = append(out, verb)
			}
		}
		next := ""
		for _, b := range c.Bases {
			switch lastIdent(b) {
			case "MethodView":
				return out
			case "View":
				if len(out) == 0 {
					return []string{"GET"} // View's own default
				}
				return out
			}
			if next == "" {
				next = b
			}
		}
		class = next
	}
	return nil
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
	if entries, _, ok := djangoScan(pyCodeLines(lines)); ok {
		return djangoRoutes(entries)
	}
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

// ---------------------------------------------------------------- NestJS

var (
	nestController = relazy.New(`^@Controller\s*\(`)
	nestVerbStart  = relazy.New(`^@(Get|Post|Put|Patch|Delete|All)\b`)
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

// nestPaths reads a @Controller's or verb decorator's paths: a string, a
// constant, a list of either, or the path key of an options object. No argument
// and no path key are the empty path; a path that is there and not known is
// UnreadPart, never "".
func nestPaths(dec string, consts func() *constSet) []readPath {
	none := []readPath{{full: true}}
	args := pyCallArgs(dec)
	if len(args) == 0 {
		return none
	}
	expr := args[0]
	if strings.HasPrefix(expr, "{") {
		ov := newCodeView(expr, scanJS)
		ov.build()
		var ok bool
		if expr, ok = jsObjectValue(ov, scanArg{0, len(expr)}, "path"); !ok {
			return none
		}
	}
	return consts().pathList(expr)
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
	var set *constSet
	consts := func() *constSet {
		if set == nil {
			set = readConsts(newCodeView(strings.Join(lines, "\n"), scanJS))
		}
		return set
	}
	var prefixes []readPath
	// @Controller decorates the NEXT class and only that one. `pending` is
	// set by the decorator and consumed by the class declaration that
	// follows; a class declared without a pending @Controller ends the
	// previous controller's scope, so a verb-named decorator inside a helper
	// class later in the file cannot borrow the prefix above it.
	pending := false
	inController := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if nestController.MatchString(trimmed) {
			dec, _ := readBalancedParen(lines, i, 15)
			prefixes, pending = nestPaths(dec, consts), true
			continue
		}
		if tsClassDecl.MatchString(trimmed) {
			inController, pending = pending, false
			continue
		}
		if !inController {
			continue
		}
		vm := nestVerbStart.FindStringSubmatch(trimmed)
		if vm == nil || !strings.Contains(trimmed, "(") {
			continue
		}
		fullDec, endLine := readBalancedParen(lines, i, 15)
		verb := strings.ToUpper(vm[1])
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
		own := balancedSegment(fullDec)
		if endLine == i {
			if mm := tsMethodDecl.FindStringSubmatch(strings.TrimSpace(trimmed[min(len(own), len(trimmed)):])); mm != nil {
				handler = mm[1]
			}
		}
		if handler == "" {
			handler = nestHandlerAfter(lines, endLine)
		}
		for _, prefix := range prefixes {
			for _, p := range nestPaths(own, consts) {
				out = append(out, Route{
					Method:     verb,
					Path:       joinPath(prefix.val, p.val),
					Handler:    handler,
					Framework:  FrameworkNest,
					Line:       i + 1,
					Confidence: model.ConfidenceHigh,
					Unresolved: unreadNote(prefix, p, readPath{full: true}),
				})
			}
		}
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

// extractCSharpMinimal is in routes_csharp_minimal.go.

// ---------------------------------------------------------------- Rust (Actix & Axum)

var (
	// rustAttr reads `#[get("/x")]` and its path-qualified spellings
	// (`#[actix_web::get("/x")]`, `#[rocket::get("/x")]`); group 1 is the
	// qualifier, if any.
	rustActixAttr = relazy.New(`^#\[\s*((?:\w+::)*)(get|post|put|patch|delete)\s*\(\s*"([^"]*)"`)
	// `#[route(GET, uri = "/x")]` (Rocket), `#[route("/x", method = "GET")]`.
	rustRouteAttr = relazy.New(`^#\[\s*((?:\w+::)*)route\s*\(`)
	rustUseRocket = relazy.New(`^\s*(?:pub\s+)?use\s+(?:::)?rocket\b|^\s*#\[macro_use\]\s*extern\s+crate\s+rocket\b`)
	rustUseActix  = relazy.New(`^\s*(?:pub\s+)?use\s+(?:::)?actix_web\b`)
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
		if m := rustRouteAttr.FindStringSubmatch(trimmed); m != nil {
			fw := FrameworkRustActix
			switch {
			case m[1] == "rocket::" || m[1] == "" && rocket && !actix:
				fw = FrameworkRustRocket
			case m[1] == "actix_web::" || m[1] == "" && actix:
			default:
				continue // some other crate's macro
			}
			dec, end := readBalancedParen(lines, i, 15)
			routePath, verbs, ok := rustRouteArgs(dec)
			if !ok {
				continue
			}
			for _, verb := range verbs {
				out = append(out, Route{Method: verb, Path: routePath, Handler: rustHandlerAfter(lines, end),
					Framework: fw, Line: i + 1, Confidence: model.ConfidenceHigh})
			}
		}
	}
	// Builder routes (Axum's .route("/x", get(h)), Actix's
	// web::scope("/p").route("/x", web::get().to(h))) are read as call
	// expressions in routes_rust_builder.go.
	return append(out, extractRustBuilder(lines, actix)...)
}

// rustRouteArgs reads the arguments of a route attribute: its path and the
// verbs this package reports.
func rustRouteArgs(dec string) (path string, verbs []string, ok bool) {
	open := strings.IndexByte(dec, '(')
	if open < 0 {
		return "", nil, false
	}
	for _, a := range splitTopLevelArgs(dec[open+1:]) {
		key, val := "", strings.TrimSpace(a)
		if k, v, named := strings.Cut(val, "="); named && !strings.HasPrefix(val, `"`) {
			key, val = strings.TrimSpace(k), strings.TrimSpace(v)
		}
		lit, quoted := stringLiteral(val, scanRust)
		switch {
		case key == "method" || key == "" && !quoted:
			if verb := strings.ToUpper(lastPathIdent(val)); !quoted && httpMethods[verb] {
				verbs = append(verbs, verb)
			} else if quoted && httpMethods[strings.ToUpper(lit)] {
				verbs = append(verbs, strings.ToUpper(lit))
			}
		case quoted && (key == "" || key == "uri" || key == "path"):
			path, ok = lit, true
		}
	}
	return path, verbs, ok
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
