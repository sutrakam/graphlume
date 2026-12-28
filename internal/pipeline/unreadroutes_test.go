package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// indexedRoutes indexes a tree and renders its endpoints as "GET /x", with
// " ?" after one whose note says part of it was not read.
func indexedRoutes(t *testing.T, tree map[string]string) []string {
	t.Helper()
	return indexedRoutesIn(t, tree, filepath.Join(t.TempDir(), "index.db"))
}

// indexedRoutesIn is indexedRoutes with the index at a path of the caller's.
func indexedRoutesIn(t *testing.T, tree map[string]string, dbPath string) []string {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, tree)
	reg, runID, _ := indexTree(t, root, dbPath)
	eps, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range eps {
		s := e.Signature
		if e.Note != "" {
			s += " ?"
			if e.Confidence == string(model.ConfidenceHigh) || e.Confidence == string(model.ConfidenceExact) {
				t.Errorf("%s: not fully read and %s", s, e.Confidence)
			}
			sym, ok, err := reg.SymbolByID(ctx, runID, e.SymbolID)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			if sym.Confidence == string(model.ConfidenceHigh) {
				t.Errorf("%s: the symbol is still high", s)
			}
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func TestPrefixesChosenInAnotherFile(t *testing.T) {
	const router = "const express = require('express');\nconst router = express.Router();\nrouter.get('/', (req, res) => res.json([]));\nrouter.delete('/:id', (req, res) => res.end());\nmodule.exports = router;\n"
	app := func(mount string) string {
		return "const express = require('express');\nconst users = require('./users');\nconst { API } = require('./paths');\nconst app = express();\nconst BASE = '/api/users';\n" + mount + "\napp.listen(3000);\n"
	}
	const goMain = "package main\n\nimport (\n\t\"example.com/s/users\"\n\t\"github.com/gin-gonic/gin\"\n)\n\nfunc main() {\n\tr := gin.Default()\n\tapi := r.Group(PREFIX)\n\tusers.Register(api.Group(\"/users\"))\n}\n"
	const goUsers = "package users\n\nimport \"github.com/gin-gonic/gin\"\n\nfunc Register(rg *gin.RouterGroup) {\n\trg.GET(\"/:id\", get)\n}\n"
	for _, c := range []struct {
		name string
		tree map[string]string
		want []string
	}{
		{"express constant", map[string]string{"app.js": app("app.use(BASE, users);"), "users.js": router},
			[]string{"GET /api/users", "DELETE /api/users/:id"}},
		{"express template", map[string]string{"app.js": app("app.use(`${BASE}/v`, users);"), "users.js": router},
			[]string{"GET /api/users/v", "DELETE /api/users/v/:id"}},
		{"express imported constant", map[string]string{"app.js": app("app.use(`${API}/u`, users);"), "users.js": router,
			"paths.js": "const API = '/v9';\nmodule.exports = { API };\n"},
			[]string{"GET /v9/u", "DELETE /v9/u/:id"}},
		{"express prefix not read", map[string]string{"app.js": app("app.use(config.apiPrefix, users);"), "users.js": router},
			[]string{"GET /… ?", "DELETE /…/:id ?"}},
		{"express two prefixes", map[string]string{"app.js": app("app.use('/a', users);\napp.use('/b', users);"), "users.js": router},
			[]string{"GET / ?", "DELETE /:id ?"}},
		{"express literal", map[string]string{"app.js": app("app.use('/u', users);"), "users.js": router},
			[]string{"GET /u", "DELETE /u/:id"}},
		{"express middleware first", map[string]string{"app.js": app("app.use(requireAuth, users);"), "users.js": router},
			[]string{"GET /", "DELETE /:id"}},
		{"express child of a mounted router", map[string]string{
			"app.ts":   "import express from 'express';\nimport { admin } from './admin';\nconst app = express();\napp.use('/admin', admin);\n",
			"admin.ts": "import express from 'express';\nexport const admin = express.Router();\nconst reports = express.Router();\nreports.get('/daily', (req, res) => { res.json({}); });\nadmin.use('/reports', reports);\n"},
			[]string{"GET /admin/reports/daily"}},
		{"fastify plugin", map[string]string{
			"app.js":       "const fastify = require('fastify')();\nfastify.register(require('./routes/v1'), { prefix: '/v1' });\n",
			"routes/v1.js": "module.exports = async function (fastify, opts) {\n  fastify.get('/things', async () => []);\n};\n"},
			[]string{"GET /v1/things"}},
		{"hono sub-app", map[string]string{
			"app.ts":   "import { Hono } from 'hono';\nimport books from './books';\nconst app = new Hono().basePath('/api');\napp.route('/books', books);\nexport default app;\n",
			"books.ts": "import { Hono } from 'hono';\nconst books = new Hono();\nbooks.get('/:id', (c) => c.text('x'));\nexport default books;\n"},
			[]string{"GET /api/books/:id"}},
		{"nest global prefix not read", map[string]string{
			"package.json": "{}", "src/main.ts": "async function b() { const app = await NestFactory.create(M); app.setGlobalPrefix(cfg.prefix); }\n",
			"src/c.controller.ts": "import { Controller, Get } from '@nestjs/common';\n@Controller('cats')\nexport class C {\n  @Get()\n  all() { return []; }\n}\n"},
			[]string{"GET /…/cats ?"}},
		{"gin group not read", map[string]string{"go.mod": "module example.com/s\n", "main.go": goMain, "users/r.go": goUsers},
			[]string{"GET /…/users/:id ?"}},
		{"gin group constant", map[string]string{"go.mod": "module example.com/s\n", "main.go": goMain + "\nconst PREFIX = \"/api\"\n", "users/r.go": goUsers},
			[]string{"GET /api/users/:id"}},
		{"fastapi websocket and unread prefix", map[string]string{
			"app/main.py":  "from fastapi import FastAPI\nfrom app import a, b\napp = FastAPI()\napp.include_router(a.router, prefix='/api')\napp.include_router(b.router, prefix=settings.API)\n",
			"app/a.py":     "from fastapi import APIRouter\nrouter = APIRouter()\n\n@router.websocket('/live')\nasync def live(ws): ...\n",
			"app/b.py":     "from fastapi import APIRouter\nrouter = APIRouter()\n\n@router.get('/x')\ndef x(): ...\n",
			"app/other.py": "x = 1\n"},
			[]string{"WS /api/live", "GET /…/x ?"}},
		{"fastapi router factory", map[string]string{
			"main.py": "from fastapi import FastAPI\nfrom f import build\napp = FastAPI()\napp.include_router(build(prefix='/a'))\napp.include_router(build(prefix=settings.P))\n",
			"f.py":    "from fastapi import APIRouter\ndef build(prefix=''):\n    router = APIRouter(prefix=prefix)\n    @router.get('/x')\n    def x(): ...\n    return router\n"},
			[]string{"GET /a/x", "GET /…/x ?"}},
		{"django include under a name", map[string]string{
			"p/urls.py":     "from django.urls import path, include\nBASE = 'api/'\nurlpatterns = [\n    path(BASE, include('q.urls')),\n    path(settings.X, include('r.urls')),\n    path('v/', include('s.urls')),\n]\n",
			"p/__init__.py": "", "q/__init__.py": "", "r/__init__.py": "", "s/__init__.py": "",
			"q/urls.py": "from django.urls import path\nfrom q import views\nurlpatterns = [\n    path('b/', views.b),\n]\n",
			"r/urls.py": "from django.urls import path\nfrom r import views\nurlpatterns = [\n    path('c/', views.c),\n]\n",
			"s/urls.py": "from django.urls import path\nfrom s import views\nurlpatterns = [\n    path('d/', views.d),\n]\n"},
			[]string{"ANY /api/b/", "ANY /…/c/ ?", "ANY /v/d/"}},
		{"hapi plugin", map[string]string{
			"s.js": "const Hapi = require('@hapi/hapi');\nconst server = Hapi.server();\nserver.register(require('./p'), { routes: { prefix: '/v1' } });\nserver.register({ plugin: require('./q'), routes: { prefix: cfg.p } });\n",
			"p.js": "const Boom = require('@hapi/boom');\nexports.plugin = { name: 'p', register: async function (server) {\n  server.route({ method: 'GET', path: '/c', handler: h });\n} };\n",
			"q.js": "const Boom = require('@hapi/boom');\nexports.plugin = { name: 'q', register: async function (server) {\n  server.route({ method: 'GET', path: '/d', handler: h });\n} };\n"},
			[]string{"GET /v1/c", "GET /…/d ?"}},
		{"laravel api routes with no loader", map[string]string{
			"routes/api.php": "<?php\nRoute::prefix('v1')->group(function () {\n    Route::get('/orders', [C::class, 'index']);\n});\n",
			"routes/web.php": "<?php\nRoute::get('/about', [C::class, 'about']);\n"},
			[]string{"GET /…/v1/orders ?", "GET /about"}},
		{"actix scope of attribute handlers", map[string]string{"src/main.rs": `use actix_web::{get, web, App};
mod users;
#[get("/items/{id}")]
async fn item() -> String { String::new() }
#[get("/free")]
async fn free() -> String { String::new() }
async fn main() {
    App::new()
        .service(web::scope("/api").service(item).service(users::list).configure(users::config))
        .service(web::scope(BASE_PATH).service(free));
}
`, "src/users.rs": `use actix_web::{get, web};
#[get("/users")]
pub async fn list() -> String { String::new() }
pub fn config(cfg: &mut web::ServiceConfig) {
    cfg.route("/conf", web::get().to(list));
}
`}, []string{"GET /api/items/{id}", "GET /…/free ?", "GET /api/users", "GET /api/conf"}},
		{"rocket mount", map[string]string{"src/main.rs": `#[macro_use] extern crate rocket;
mod other;
#[get("/<name>")]
fn hello(name: &str) -> String { name.into() }
#[launch]
fn rocket() -> _ {
    rocket::build().mount("/hello", routes![hello, other::bye])
}
`, "src/other.rs": "use rocket::get;\n#[get(\"/bye\")]\npub fn bye() -> &'static str { \"\" }\n"},
			[]string{"GET /hello/<name>", "GET /hello/bye"}},
		{"axum nest", map[string]string{"src/main.rs": `use axum::{routing::get, Router};
mod users;
async fn main() {
    let api = Router::new().route("/ping", get(ping));
    let app = Router::new().nest("/api", api).nest("/users", users::router()).merge(billing());
}
fn billing() -> Router {
    Router::new().route("/bill", get(ping))
}
async fn ping() {}
`, "src/users.rs": "use axum::{routing::get, Router};\npub fn router() -> Router {\n    let r = Router::new().route(\"/all\", get(all));\n    r\n}\nasync fn all() {}\n"},
			[]string{"GET /api/ping", "GET /users/all", "GET /bill"}},
		{"ktor extension functions", map[string]string{
			"src/App.kt":  "package app\nimport io.ktor.server.routing.*\nfun Application.module() {\n    routing {\n        route(\"/api\") { customerRoutes() }\n        route(cfg.p) { otherRoutes() }\n    }\n}\nfun Route.customerRoutes() {\n    get(\"/customers\") { call.respondText(\"x\") }\n}\n",
			"src/More.kt": "package app\nimport io.ktor.server.routing.*\nfun Route.otherRoutes() {\n    get(\"/other\") { call.respondText(\"x\") }\n}\n"},
			[]string{"GET /api/customers", "GET /…/other ?"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := indexedRoutes(t, c.tree)
			sort.Strings(c.want)
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}
