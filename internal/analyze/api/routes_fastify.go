package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

var (
	// A file naming Fastify itself or one of its plugin packages
	// (`fastify-plugin`, `fastify-piscina`, `@fastify/env`).
	fastifyImport = relazy.New(`['"](?:fastify(?:-[\w-]+)?|@fastify/[\w-]+)['"]`)
	fastifyURL    = relazy.New(`^(?:url|path)\s*:\s*(\S[\s\S]*)$`)
	fastifyMethod = relazy.New(`^method\s*:\s*(?:\[([^\]]*)\]|['"](\w+)['"])\s*$`)
	fastifyHandle = relazy.New(`^handler\s*:\s*([A-Za-z_$][\w$.]*)\s*$`)
	// `handler (req, reply) {` and `async handler(req, reply) {`.
	fastifyHandlerMethod = relazy.New(`^(?:async\s+)?handler\s*\(`)
	// `export const autoPrefix = '/_app'`: @fastify/autoload mounts every
	// route of the plugin under it.
	fastifyAutoPrefix = relazy.New(`(?m)^\s*(?:export\s+const\s+|module\.exports\.|exports\.)autoPrefix\s*=\s*['"]([^'"]*)['"]`)
	// A route plugin: `async function admin (fastify, opts)`,
	// `module.exports = async (fastify, opts) =>`. The first parameter is the
	// instance routes are declared on.
	fastifyPluginParam = relazy.New(`(?:function\s*[\w$]*\s*\(|=\s*(?:async\s+)?\()\s*([A-Za-z_$][\w$]*)\s*,\s*(?:opts|options|_opts|_options|_)\b`)
)

// extractFastify reads `fastify.route({ method, url, handler })`. A route
// without a literal url or a literal method is not reported.
//
// A route plugin need not import Fastify: it is a function of the instance,
// `export default async function (fastify, opts) { fastify.route(...) }`, and
// the old gate on the file naming the package dropped every route of such a
// plugin. A file that does not name Fastify is read when the receiver is the
// instance parameter of a plugin function and the object has a handler, and
// never in a hapi file, whose server.route takes the same object.
func extractFastify(lines []string) []Route {
	src := strings.Join(lines, "\n")
	named := fastifyImport.MatchString(src)
	if !named && hapiImport.MatchString(src) {
		return nil
	}
	instances := map[string]bool{}
	for _, m := range fastifyPluginParam.FindAllStringSubmatch(src, -1) {
		instances[m[1]] = true
	}
	if !named && len(instances) == 0 {
		return nil
	}
	prefix := ""
	if m := fastifyAutoPrefix.FindStringSubmatch(src); m != nil {
		prefix = m[1]
	}
	v := newCodeView(src, scanJS)
	consts := readConsts(v)
	plugins := ExpressRouters([]byte(src)).plugins
	var out []Route
	for _, c := range v.allCalls() {
		if c.Name != "route" || len(c.Args) != 1 || c.RecvStart >= c.NameStart {
			continue
		}
		recv := strings.TrimPrefix(v.recv(c), "this.")
		if !jsIdentPath.MatchString(recv) {
			continue
		}
		obj := c.Args[0]
		if v.code[obj.Start] != '{' {
			continue
		}
		var path readPath
		var handler string
		var methods []string
		var inline inlineAt
		hasHandler := false
		for _, kv := range v.splitArgs(obj.Start+1, obj.End-1) {
			text := strings.TrimSpace(v.arg(kv))
			if m := fastifyURL.FindStringSubmatch(text); m != nil {
				path = consts.path(m[1])
			}
			if m := fastifyMethod.FindStringSubmatch(text); m != nil {
				methods = m[2:3]
				if m[1] != "" {
					methods = nil
					for _, q := range quotedString.FindAllStringSubmatch(strings.ReplaceAll(m[1], "'", `"`), -1) {
						methods = append(methods, q[1])
					}
				}
			}
			if text == "handler" {
				hasHandler, handler = true, "handler" // `{ handler }`
				continue
			}
			if fastifyHandlerMethod.MatchString(text) {
				// A method shorthand: `async handler (req, reply) { ... }`.
				hasHandler = true
				inline = v.inlineSpanAt(kv)
				continue
			}
			key, _, _ := strings.Cut(text, ":")
			key = strings.TrimSpace(key)
			if key != "handler" {
				continue
			}
			hasHandler = true
			if m := fastifyHandle.FindStringSubmatch(text); m != nil {
				handler = lastIdent(m[1])
				continue
			}
			colon := strings.Index(v.code[kv.Start:kv.End], ":")
			value := scanArg{Start: kv.Start + colon + 1, End: kv.End}
			for value.Start < value.End && strings.ContainsRune(" \t\r\n", rune(v.code[value.Start])) {
				value.Start++
			}
			if v.funcLiteral(value) {
				inline = v.inlineSpanAt(value)
			}
		}
		if path.val == "" || len(methods) == 0 {
			continue
		}
		if !named && (!instances[recv] || !hasHandler) {
			continue
		}
		full := joinRoutePath(joinRoutePath(plugins.prefix(c.NameStart), prefix), path.val)
		for _, m := range methods {
			verb := strings.ToUpper(m)
			if !httpMethods[verb] {
				continue
			}
			r := Route{
				Method: verb, Path: full, Handler: handler,
				Unresolved: unreadNote(readPath{full: true}, path, readPath{full: true}),
				Framework:  FrameworkFastify, Line: v.line(c.NameStart), Confidence: model.ConfidenceHigh,
			}
			r.setInline(inline)
			out = append(out, r)
		}
	}
	return out
}
