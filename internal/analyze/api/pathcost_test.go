package api

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// scalesWith fails when run on an input four times as large costs far more
// than four times as much. Any quadratic step makes that sixteen times. The
// best of several tries counts, and work under a millisecond is not compared,
// so a busy machine does not decide the result.
func scalesWith(t *testing.T, n int, gen func(n int) string, run func(src string)) {
	t.Helper()
	cost := func(src string) time.Duration {
		best := time.Duration(0)
		for i := 0; i < 3; i++ {
			start := time.Now()
			run(src)
			if d := time.Since(start); i == 0 || d < best {
				best = d
			}
			if best > 5*time.Second {
				break
			}
		}
		return max(best, time.Millisecond)
	}
	small, large := gen(n), gen(4*n)
	var a, b time.Duration
	for try := 0; try < 4; try++ {
		if a, b = cost(small), cost(large); b <= 10*a {
			return
		}
		if b > 5*time.Second {
			break
		}
	}
	t.Errorf("%d bytes took %v, %d bytes took %v", len(small), a, len(large), b)
}

func TestPathWorkStaysProportional(t *testing.T) {
	extract := func(file string) func(string) {
		return func(src string) { Extract(file, []byte(src)) }
	}
	nested := func(head, open, inner, closing, tail string) func(int) string {
		return func(n int) string {
			return head + strings.Repeat(open, n) + inner + strings.Repeat(closing, n) + tail
		}
	}
	rust := func(src string) { RustRouters([]byte(src)) }
	for _, tc := range []struct {
		name string
		n    int
		gen  func(int) string
		run  func(string)
	}{
		{"constants doubling", 6, func(n int) string {
			var b strings.Builder
			b.WriteString("import express from 'express';\nconst app = express();\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "const K%d = K%d + K%d;\n", i, i+1, i+1)
			}
			fmt.Fprintf(&b, "const K%d = '/a';\napp.get(K0, h);\n", n)
			return b.String()
		}, extract("a.js")},
		{"templates doubling", 6, func(n int) string {
			var b strings.Builder
			b.WriteString("import express from 'express';\nconst app = express();\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "const K%d = `${K%d}${K%d}`;\n", i, i+1, i+1)
			}
			fmt.Fprintf(&b, "const K%d = '/a';\napp.get(K0, h);\n", n)
			return b.String()
		}, extract("a.js")},
		{"nested parentheses in a path", 4000, nested("import express from 'express';\nconst app = express();\napp.get(", "(", "'/a'", ")", ", h);\n"), extract("a.js")},
		{"constants of many types", 1500, func(n int) string {
			var b strings.Builder
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "class C%d { static final String P = \"/a%d\"; }\n", i, i)
			}
			return b.String() + "@RestController class R { @GetMapping(C1.P) public String x() { return null; } }\n"
		}, extract("R.java")},
		{"const groups in one another", 1500, nested("package p\n\nimport \"net/http\"\n\nfunc f(r *http.ServeMux) { r.Handle(P, h) }\n", "const (\n", "P = \"/a\"\n", ")\n", ""), extract("a.go")},
		{"plugins registering plugins", 4, func(n int) string {
			var b strings.Builder
			b.WriteString("const fastify = require('fastify')();\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "async function p%d(app, opts) {\n  app.register(p%d, { prefix: '/a' });\n  app.register(p%d, { prefix: '/a' });\n  app.register(p%d, { prefix: '/a' });\n}\n", i, i+1, i+1, i+1)
			}
			fmt.Fprintf(&b, "async function p%d(app, opts) { app.get('/x', h); }\nfastify.register(p0, { prefix: '/a' });\n", n)
			return b.String()
		}, extract("a.js")},
		{"many plugins and routes", 700, func(n int) string {
			var b strings.Builder
			b.WriteString("const fastify = require('fastify')();\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "fastify.register(async (app, opts) => { app.get('/x', h); }, { prefix: '/a%d' });\n", i)
			}
			return b.String()
		}, extract("a.js")},
		{"functions without a body", 3000, func(n int) string {
			return "const fastify = require('fastify')();\nfastify.register(p, {});\n" + strings.Repeat("function f()\n", n) + "{}"
		}, extract("a.js")},
		{"hapi routes in one another", 150, nested("const Hapi = require('@hapi/hapi');\n", "server.route({ method: 'GET', path: '/a', handler: () => { ", "", " } });", ""), extract("a.js")},
		{"use groups", 2500, nested("use a::", "{a::", "b", "}", ";\n"), rust},
		{"a long use path", 1500, func(n int) string {
			return "use " + strings.Repeat("a::", n) + "{" + strings.Repeat("b,", n) + "};\n"
		}, rust},
		{"services in one another", 1500, nested("fn f() { let app = ", "App::new().service(", "x", ")", "; }\n"), rust},
		{"many functions and calls", 1000, func(n int) string {
			return strings.Repeat("fn f() { a.service(b); }\n", n)
		}, rust},
		{"a tail of blanks", 6000, func(n int) string {
			return "fn f() { " + strings.Repeat(";", n) + strings.Repeat(" ", n) + "}\n"
		}, rust},
		{"axum nests in one another", 700, nested("use axum::Router;\nfn f() { let app = ", "Router::new().nest(\"/a\", ", "Router::new().route(\"/x\", get(h))", ")", "; }\n"), extract("a.rs")},
		{"axum routes in one chain", 1500, func(n int) string {
			return "use axum::Router;\nfn f() { let app = Router::new()" + strings.Repeat(".route(\"/x\", get(h))\n", n) + "; }\n"
		}, extract("a.rs")},
		{"ktor blocks in one another", 700, nested("import io.ktor.server.routing.*\nfun main() { routing { ", "route(\"/a\") { get(\"/x\") { }\n", "", "}", " } }\n"), extract("a.kt")},
		{"many ktor functions", 700, func(n int) string {
			return "import io.ktor.server.routing.*\n" + strings.Repeat("fun Route.f() { get(\"/x\") { } }\n", n)
		}, extract("a.kt")},
		{"gorilla calls in one chain", 700, func(n int) string {
			return "package p\n\nimport \"github.com/gorilla/mux\"\n\nfunc f() {\n\tr := mux.NewRouter()\n\tr" + strings.Repeat(".HandleFunc(\"/x\", h)", n) + ".Methods(\"GET\")\n}\n"
		}, extract("a.go")},
		{"groups in one line", 1500, nested("package p\n\nimport \"github.com/go-chi/chi/v5\"\n\nfunc f() {\n\tr := chi.NewRouter()\n\t", "r.Group(func", "", ")", "\n}\n"), extract("a.go")},
		{"routers mounted on themselves", 6, func(n int) string {
			return "from fastapi import APIRouter\na = APIRouter(prefix='/a')\n" + strings.Repeat("a.include_router(a, prefix='/b')\n", n) + "@a.get('/x')\ndef x(): ...\n"
		}, extract("a.py")},
		{"python functions and constants", 400, func(n int) string {
			var b strings.Builder
			b.WriteString("from fastapi import APIRouter\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "P%d = '/a'\ndef f%d(prefix='/x'):\n    r = APIRouter(prefix=prefix)\n    @r.get('/x')\n    def x(): ...\n    return r\n", i, i)
			}
			return b.String()
		}, extract("a.py")},
		{"one constant many times in a format", 1500, func(n int) string {
			return "from fastapi import APIRouter\nr = APIRouter()\nA = '/" + strings.Repeat("a", n) + "'\n@r.get(f'" + strings.Repeat("{A}", n) + "')\ndef x(): ...\n"
		}, extract("a.py")},
	} {
		t.Run(tc.name, func(t *testing.T) { scalesWith(t, tc.n, tc.gen, tc.run) })
	}
}
