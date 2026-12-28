package api

import (
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// routeLines renders a file's routes as "GET /x", with " ?" after a route
// that says part of it was not read. A route is never both unread and high.
func routeLines(t *testing.T, path, src string) []string {
	t.Helper()
	var out []string
	for _, r := range Extract(path, []byte(src)) {
		s := r.Signature()
		if r.Unresolved != "" {
			s += " ?"
			if r.Confidence == model.ConfidenceHigh {
				t.Errorf("%s is not fully read and still high", s)
			}
			if !strings.HasPrefix(r.Unresolved, model.UnreadRouteDoc) {
				t.Errorf("%s: note %q does not start with %q", s, r.Unresolved, model.UnreadRouteDoc)
			}
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

type routeCase struct {
	name, path, src string
	want            []string
}

func runRouteCases(t *testing.T, cases []routeCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := routeLines(t, c.path, c.src)
			sort.Strings(c.want)
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestSpringConstantsArraysAndUnreadPaths(t *testing.T) {
	const imp = "package a;\nimport org.springframework.web.bind.annotation.*;\n"
	runRouteCases(t, []routeCase{
		{"class constant of the same file", "C.java", imp + `@RestController
@RequestMapping(Paths.BASE + "/a")
public class C {
  private static final String PDF = "/{id}/pdf";
  @GetMapping("/x") public String x() { return ""; }
  @GetMapping(PDF)
  public String pdf() { return ""; }
}
class Paths { static final String ROOT = "/api"; static final String BASE = ROOT + "/v2"; }
`, []string{"GET /api/v2/a/x", "GET /api/v2/a/{id}/pdf"}},
		{"arrays of paths and methods", "C.java", imp + `@RestController
@RequestMapping("/r")
public class C {
  @RequestMapping(value = {"/one", "/two"}, method = {RequestMethod.PUT, RequestMethod.PATCH})
  public String y() { return ""; }
  @DeleteMapping({"/{id}", "/{id}/hard"})
  public void d() {}
}
`, []string{"PUT /r/one", "PATCH /r/one", "PUT /r/two", "PATCH /r/two", "DELETE /r/{id}", "DELETE /r/{id}/hard"}},
		{"a class prefix of two paths", "C.java", imp + `@RequestMapping({"/v1", "/v2"})
public class C {
  @GetMapping("/x")
  public String x() { return ""; }
}
`, []string{"GET /v1/x", "GET /v2/x"}},
		{"constants of another file", "C.java", imp + `@RequestMapping(ApiPaths.INVOICES)
public class C {
  @GetMapping("/x")
  public String x() { return ""; }
  @GetMapping(ApiPaths.PDF)
  public String y() { return ""; }
  @PostMapping
  public String z() { return ""; }
}
`, []string{"GET /…/x ?", "GET /…/… ?", "POST /… ?"}},
		{"a method not read", "C.java", imp + `public class C {
  @RequestMapping(value = "/x", method = Verbs.MINE)
  public String x() { return ""; }
}
`, []string{"ANY /x ?"}},
		{"a constant of another class is not borrowed", "C.java", imp + `@RequestMapping(Other.BASE)
public class C {
  static final String BASE = "/mine";
  @GetMapping("/x")
  public String x() { return ""; }
}
`, []string{"GET /…/x ?"}},
		{"kotlin", "C.kt", `package a
import org.springframework.web.bind.annotation.*
const val BASE = "/api"
@RestController
@RequestMapping("$BASE/k")
class C {
  @GetMapping(value = ["/a", "/b"])
  fun a() = ""
  @GetMapping("${Cfg.x}/c")
  fun c() = ""
}
`, []string{"GET /api/k/a", "GET /api/k/b", "GET /api/k/…/c ?"}},
		{"literals and media types are unchanged", "C.java", imp + `@RequestMapping("/orders")
public class C {
  @GetMapping
  public String a() { return ""; }
  @PostMapping(value = "/{id}/cancel", consumes = "application/json")
  public String b() { return ""; }
  @GetMapping(produces = "application/json")
  public String c() { return ""; }
  @GetMapping(path = "/p", produces = MediaType.APPLICATION_JSON_VALUE)
  public String d() { return ""; }
  @PutMapping(consumes = MediaType.APPLICATION_JSON_VALUE)
  public String e() { return ""; }
}
`, []string{"GET /orders", "POST /orders/{id}/cancel", "GET /orders", "GET /orders/p", "PUT /orders"}},
	})
}

func TestJVMAnnotationConstants(t *testing.T) {
	runRouteCases(t, []routeCase{
		{"jax-rs", "R.java", `package r;
import jakarta.ws.rs.*;
@Path(Paths.USERS)
public class R {
    static final String ONE = "{id}";
    @GET
    @Path(ONE)
    public String one() { return ""; }
}
`, []string{"GET /…/{id} ?"}},
		{"micronaut", "M.java", `package r;
import io.micronaut.http.annotation.*;
@Controller(M.BASE)
public class M {
    static final String BASE = "/m";
    @Get("/x")
    public String x() { return ""; }
    @Get(Other.Y)
    public String y() { return ""; }
    @Post(consumes = "text/plain")
    public String z() { return ""; }
}
`, []string{"GET /m/x", "GET /m/… ?", "POST /m"}},
	})
}

func TestGoRouterFormsPrefixesAndMethods(t *testing.T) {
	file := func(imp, body string) string {
		return "package x\n\nimport (\n\t\"net/http\"\n\t\"" + imp + "\"\n)\n\n" + body
	}
	runRouteCases(t, []routeCase{
		{"gorilla subrouter", "m.go", file("github.com/gorilla/mux", `func main() {
	r := mux.NewRouter()
	s := r.PathPrefix("/api").Subrouter()
	s.HandleFunc("/a", a).Methods(http.MethodDelete)
	s.HandleFunc("/b", a).Methods("GET", "PUT")
	s.HandleFunc("/c", a).
		Methods(http.MethodPost)
	s.HandleFunc("/d", a).Methods(verb)
	r.HandleFunc("/e", a)
}
`), []string{"DELETE /api/a", "GET /api/b", "PUT /api/b", "POST /api/c", "ANY /api/d ?", "ANY /e"}},
		{"on one line", "m.go", file("github.com/gorilla/mux", `func M() { r := mux.NewRouter(); s := r.PathPrefix("/api").Subrouter(); s.HandleFunc("/a", a).Methods(http.MethodDelete) }
`), []string{"DELETE /api/a"}},
		{"gin Handle and Any", "g.go", file("github.com/gin-gonic/gin", `func main() {
	r := gin.Default()
	r.Handle("PATCH", "/legacy", h)
	r.Handle(http.MethodPut, "/two", h)
	r.Handle(verb, "/three", h)
	r.Any("/any", h)
	r.Match([]string{"GET", http.MethodPost}, "/m", h)
	slog.Any("/not", h)
}
`), []string{"PATCH /legacy", "PUT /two", "ANY /three ?", "ANY /any", "GET /m", "POST /m"}},
		{"echo and chi forms", "e.go", file("github.com/labstack/echo/v4", `func main() {
	e := echo.New()
	g := e.Group("/echo", mw)
	g.Add("PUT", "/u/:id", h)
}
func other() {
	r := chi.NewRouter()
	r.Route("/v1", func(r chi.Router) {
		r.Method("PATCH", "/profile", h)
		r.MethodFunc("POST", "/f", h)
		r.HandleFunc("/any", h)
	})
}
`), []string{"PUT /echo/u/:id", "PATCH /v1/profile", "POST /v1/f", "ANY /v1/any"}},
		{"constants of the same file", "c.go", file("github.com/go-chi/chi/v5", `const usersPath = "/users"
const (
	root = "/api"
	v2   = root + "/v2"
)
func main() {
	r := chi.NewRouter()
	r.Route(v2, func(r chi.Router) {
		r.Get(usersPath, list)
		r.Get("/x", list)
	})
}
`), []string{"GET /api/v2/users", "GET /api/v2/x"}},
		{"prefixes that are not read", "u.go", file("github.com/gin-gonic/gin", `func main() {
	r := gin.Default()
	v1 := r.Group(cfg.Prefix)
	v1.GET("/x", h)
	v2 := r.Group(fmt.Sprintf("/%s", v))
	v2.GET("/y", h)
	r.GET(cfg.Path, h)
	r.GET(cfg.Path+"/z", h)
}
`), []string{"GET /…/x ?", "GET /…/y ?", "GET /… ?", "GET /…/z ?"}},
		{"a closure and a subrouter not read", "u.go", file("github.com/gorilla/mux", `func main() {
	r := mux.NewRouter()
	s := r.PathPrefix(base).Subrouter()
	s.HandleFunc("/a", a)
	c := chi.NewRouter()
	c.Route(prefix(), func(r chi.Router) {
		r.Get("/b", b)
	})
	c.Group(func(r chi.Router) {
		r.Get("/c", func(w http.ResponseWriter, r *http.Request) {})
	})
}
`), []string{"ANY /…/a ?", "GET /…/b ?", "GET /c"}},
		{"net/http is unchanged", "n.go", "package x\n\nimport \"net/http\"\n\n" + `func main() {
	mux := http.NewServeMux()
	mux.Handle("/x", h)
	mux.HandleFunc("GET /y", h)
	http.HandleFunc("/z", h)
	mux.Handle("HEAD /w", h)
	c.Get(url, nil)
	http.Get("http://a/b")
	cache.Get(key, h)
	reg.Handle("TASK", "run", h)
}
`, []string{"ANY /x", "GET /y", "ANY /z"}},
	})
}

func TestJSPrefixesHeldInNames(t *testing.T) {
	runRouteCases(t, []routeCase{
		{"express constants", "app.js", `const express = require("express");
const BASE = "/api";
const PATHS = { users: "/users" };
const app = express();
const a = express.Router();
const b = express.Router();
const c = express.Router();
app.use(BASE, a);
app.use(` + "`${BASE}/b`" + `, auth, b);
app.use(BASE + PATHS.users, c);
a.get("/x", h);
b.get("/x", h);
c.get("/x", h);
app.get(PATHS.users, h);
app.get(["/m", "/n"], h);
`, []string{"GET /api/x", "GET /api/b/x", "GET /api/users/x", "GET /users", "GET /m", "GET /n"}},
		{"express prefixes that are not read", "app.js", `const express = require("express");
const app = express();
const a = express.Router();
const b = express.Router();
const c = express.Router();
app.use(config.apiPrefix, a);
app.use(` + "`${config.root}/b`" + `, b);
app.use(requireAuth, c);
a.get("/x", h);
b.get("/x", h);
c.get("/x", h);
app.get(settings.path, h);
`, []string{"GET /…/x ?", "GET /…/b/x ?", "GET /x", "GET /… ?"}},
		{"a router mounted after its child", "app.js", `const express = require("express");
const app = express();
const admin = express.Router();
const reports = express.Router();
reports.get("/daily", h);
admin.use("/reports", reports);
app.use("/admin", admin);
`, []string{"GET /admin/reports/daily"}},
		{"koa nested routers", "a.js", `const Koa = require("koa");
const Router = require("@koa/router");
const app = new Koa();
const router = new Router({ prefix: "/koa" });
const posts = new Router();
const tags = new Router({ prefix: cfg.tags });
posts.get("/", list);
tags.get("/t", list);
router.get("/r", list);
router.use("/posts", posts.routes(), posts.allowedMethods());
app.use(router.routes()).use(tags.routes());
`, []string{"GET /koa/posts", "GET /…/t ?", "GET /koa/r"}},
		{"fastify plugins", "f.js", `import Fastify from "fastify";
const fastify = Fastify();
async function v1(instance, opts) {
  instance.get("/things/:id", get);
  instance.route({ method: ["POST", "PUT"], url: "/things", handler: put });
}
fastify.register(v1, { prefix: "/v1" });
fastify.register(async (i) => { i.get("/inline", get); }, { prefix: "/v2" });
fastify.register(async (i) => { i.get("/u", get); }, { prefix: cfg.p });
fastify.register(async (i) => { i.get("/plain", get); });
fastify.get("/health", get);
`, []string{"GET /v1/things/:id", "POST /v1/things", "PUT /v1/things", "GET /v2/inline", "GET /…/u ?", "GET /plain", "GET /health"}},
		{"hono base path", "h.js", `import { Hono } from "hono";
const books = new Hono();
books.get("/", list).post("/", add);
books.get("/:id", one);
const app = new Hono().basePath("/hono");
app.route("/books", books);
app.on(["PUT", "DELETE"], "/cache", clear);
app.get("/top", list);
const admin = app.basePath("/admin");
admin.get("/s", list);
`, []string{"GET /hono/books", "POST /hono/books", "GET /hono/books/:id", "PUT /hono/cache", "DELETE /hono/cache", "GET /hono/top", "GET /hono/admin/s"}},
	})
}

func TestPythonPrefixesHeldInNames(t *testing.T) {
	runRouteCases(t, []routeCase{
		{"fastapi", "m.py", `from fastapi import APIRouter, FastAPI
BASE = "/api"
app = FastAPI()
a = APIRouter(prefix=BASE + "/a")
b = APIRouter(prefix=settings.B)
c = APIRouter()
d = APIRouter()

@a.get("/x")
def ax(): ...

@b.get("/x")
def bx(): ...

@c.get("/x")
def cx(): ...

@c.websocket("/live")
async def live(ws): ...

@d.get("/x")
def dx(): ...

@app.get(PATHS.one, tags=["users"])
def one(): ...

app.include_router(c, prefix=f"{settings.API}/c")
app.include_router(d, prefix="/d")
`, []string{"GET /api/a/x", "GET /…/x ?", "GET /…/c/x ?", "WS /…/c/live ?", "GET /d/x", "GET /… ?"}},
		{"flask", "f.py", `from flask import Blueprint
bp = Blueprint("a", __name__, url_prefix=PREFIX)

@bp.route("/x", methods=["POST"])
def x(): ...
`, []string{"POST /…/x ?"}},
	})
}

func TestOtherFrameworksSayAPrefixIsNotRead(t *testing.T) {
	runRouteCases(t, []routeCase{
		{"ktor", "A.kt", `package app
import io.ktor.server.routing.*
const val BASE = "/base"
fun Application.module() {
    routing {
        route(BASE) { get("/one") { a() } }
        route(cfg.path) {
            get("/two") { a() }
        }
        get("/three") { client.get("/no") }
    }
}
`, []string{"GET /base/one", "GET /…/two ?", "GET /three"}},
		{"axum and actix builders", "m.rs", `use axum::{routing::get, Router};
const BASE: &str = "/base";
fn app() -> Router {
    Router::new()
        .nest(BASE, Router::new().route("/one", get(one)))
        .nest(cfg.path, Router::new().route("/two", get(two)))
        .route("/three", get(three))
}
`, []string{"GET /base/one", "GET /…/two ?", "GET /three"}},
		{"minimal api groups", "P.cs", `var g = app.MapGroup(Routes.Base);
g.MapGet("/a", H);
var h = app.MapGroup("/h");
h.MapGet("/b", H);
app.MapGroup(Routes.Base).MapGet("/c", H);
`, []string{"GET /…/a ?", "GET /h/b", "GET /…/c ?"}},
		{"aspnet controllers", "C.cs", `[Route(Routes.Base)]
public class OrdersController : ControllerBase
{
    [HttpGet("{id}")]
    public IActionResult One(int id) => Ok();
    [HttpPost(Routes.Add)]
    public IActionResult Add() => Ok();
}
`, []string{"GET /…/{id} ?", "POST /…/… ?"}},
		{"laravel groups", "routes/web.php", `<?php
Route::prefix(config('app.p'))->group(function () {
    Route::get('/a', [C::class, 'a']);
});
Route::prefix('v1')->group(function () {
    Route::get('/b', [C::class, 'b']);
});
`, []string{"GET /…/a ?", "GET /v1/b"}},
		{"symfony", "C.php", `<?php
#[Route(self::BASE)]
class C {
    #[Route('/a', name: 'a', methods: ['GET'])]
    public function a() {}
}
`, []string{"GET /…/a ?"}},
		{"vapor", "r.swift", `import Vapor
func routes(_ app: Application) throws {
    let v1 = app.grouped(Paths.base, "x")
    v1.get("a", use: a)
    let p = app.grouped(AuthMiddleware())
    p.get("b", use: b)
}
`, []string{"GET /…/x/a ?", "GET /b"}},
	})
}

// Two factories of one file may each build a local `router`: the prefix of
// one is not the other's, and a parameter with a default is that default until
// a call says otherwise.
func TestPythonFactoryPrefixesStayInTheirFunction(t *testing.T) {
	const imp = "from fastapi import APIRouter\n"
	runRouteCases(t, []routeCase{
		{"default", "a.py", imp + `def one():
    router = APIRouter()
    @router.get("/a")
    async def a(): ...
    return router

def two(prefix=""):
    router = APIRouter(prefix=prefix)
    @router.get("/b")
    async def b(): ...
    return router
`, []string{"GET /a", "GET /b"}},
		{"no default, and two literals", "a.py", imp + `def one(prefix):
    router = APIRouter(prefix=prefix)
    @router.get("/a")
    async def a(): ...
    return router

def two():
    router = APIRouter(prefix="/two")
    @router.get("/b")
    async def b(): ...
    return router

def three():
    router = APIRouter(prefix="/three")
    @router.get("/c")
    async def c(): ...
    return router
`, []string{"GET /…/a ?", "GET /two/b", "GET /three/c"}},
	})
}

// A path may hold a URL; only a value that is one is no route.
func TestGoRoutePathHoldingAURLIsKept(t *testing.T) {
	src := `package a

import "net/http"

func Register(mux *http.ServeMux) {
	mux.HandleFunc("/docs/https://example.com/spec", Spec)
	mux.HandleFunc("GET /proxy/http://x", Proxy)
	client.Handle("https://example.com/hook", hook)
}
`
	var got []string
	for _, r := range Extract("a/routes.go", []byte(src)) {
		got = append(got, r.Signature())
	}
	want := []string{"ANY /docs/https://example.com/spec", "GET /proxy/http://x"}
	if !slices.Equal(got, want) {
		t.Errorf("routes = %q; want %q", got, want)
	}
}

func TestExpressRoutePathHoldingAURLIsKept(t *testing.T) {
	src := "const express = require('express');\nconst app = express();\nconst P = '/docs/https://example.com/spec';\n" +
		"app.get('/a/https://example.com/x', show);\napp.get(P, show);\n"
	var got []string
	for _, r := range Extract("app.js", []byte(src)) {
		got = append(got, r.Signature())
	}
	want := []string{"GET /a/https://example.com/x", "GET /docs/https://example.com/spec"}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("routes = %q; want %q", got, want)
	}
}
