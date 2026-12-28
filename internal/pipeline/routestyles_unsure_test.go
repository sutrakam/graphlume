package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRouteStylesNotGuessed: what two files disagree on, or no file says, is
// marked and never filled in.
func TestRouteStylesNotGuessed(t *testing.T) {
	empty := migratedIndex(t)
	for _, s := range []routeStyle{
		{name: "constant with two values", src: goModStyle + `== main.go
package main

import "github.com/labstack/echo/v4"

func main() {
	e := echo.New()
	e.GET(other, h)
}
== a.go
package main

const other = "/a"
== b.go
package main

const other = "/b"
`, want: "GET /… ?"},
		{name: "constant only a test declares", src: goModStyle + `== main.go
package main

import "github.com/labstack/echo/v4"

func main() {
	e := echo.New()
	e.GET(other, h)
}
== a_test.go
package main

const other = "/a"
`, want: "GET /… ?"},
		{name: "router mounted, and one that is not", src: "== app.js\n" + expressHead + `
const app = express();
app.use('/api', require('./a'));
== a.js
const router = require('express').Router();
router.get('/x', h);
module.exports = router;
== b.js
const router = require('express').Router();
router.get('/y', h);
module.exports = router;
`, want: "GET /api/x; GET /y ?"},
		{name: "router mounted twice in one file", src: "== main.py\n" + fastapiHead + `
app = FastAPI()
router = APIRouter()

@router.get("/x")
def a(): ...

app.include_router(router, prefix="/v1")
app.include_router(router, prefix="/v2")
`, want: "GET /…/x ?"},
		{name: "blueprint nothing registers", src: "== a.py\n" + flaskHead + `
bp = Blueprint("a", __name__, url_prefix="/a")

@bp.route("/x")
def x(): ...
`, want: "GET /a/x ?"},
		{name: "routes file loaded under two prefixes", src: `== routes/web.php
<?php
Route::prefix('a')->group(base_path('routes/x.php'));
Route::prefix('b')->group(base_path('routes/x.php'));
== routes/x.php
<?php
Route::get('/z', [C::class, 'a']);
`, want: "GET /z ?"},
		{name: "resource class of another file", src: `== App.kt
package app
import io.ktor.server.resources.*
import io.ktor.server.routing.*
fun Application.module() {
    routing {
        get<Articles> { a -> call.respondText("x") }
    }
}
`, want: "GET /… ?"},
		{name: "collection nothing registers", src: `== A.swift
import Vapor
struct A: RouteCollection {
    func boot(routes: RoutesBuilder) throws {
        routes.get("me", use: show)
    }
}
`, want: "GET /me ?"},
	} {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			db := filepath.Join(t.TempDir(), "index.db")
			if err := os.WriteFile(db, empty, 0o600); err != nil {
				t.Fatal(err)
			}
			got := strings.Join(indexedRoutesIn(t, styleTree(s.src), db), "; ")
			if want := strings.Join(splitRoutes(s.want), "; "); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// TestRouteConstantsFollowAChange: the file that changes holds nothing but a
// constant, and the route that uses it is in another one.
func TestRouteConstantsFollowAChange(t *testing.T) {
	for _, c := range []struct{ name, src, file, from, to, before, after string }{
		{"go", goModStyle + "== main.go\n" + echoHead + `
func main() {
	e := echo.New()
	e.GET(other, h)
}
== consts.go
package main

const other = "/old"
`, "consts.go", "/old", "/new", "GET /old", "GET /new"},
		{"js", "== app.js\n" + expressHead + `
const { USERS } = require('./paths');
const app = express();
app.get(USERS, h);
== paths.js
exports.USERS = '/old';
`, "paths.js", "/old", "/new", "GET /old", "GET /new"},
		{"python", "== main.py\n" + fastapiHead + `from paths import USERS
app = FastAPI()

@app.get(USERS)
def a(): ...
== paths.py
USERS = "/old"
`, "paths.py", "/old", "/new", "GET /old", "GET /new"},
		{"java, constant gone", "== a/A.java\npackage a;\n" + springImports + `
@RestController
public class A {
    @GetMapping(Paths.BASE)
    public String a() { return ""; }
}
== a/Paths.java
package a;
final class Paths {
    static final String BASE = "/old";
}
`, "a/Paths.java", "BASE", "GONE", "GET /old", "GET /… ?"},
		{"swift", `== routes.swift
import Vapor
func routes(_ app: Application) throws {
    app.get(Paths.users) { req in "x" }
}
== Paths.swift
enum Paths {
    static let users = "old"
}
`, "Paths.swift", "old", "new", "GET /old", "GET /new"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tree := styleTree(c.src)
			h := newHarness(t, tree)
			names := func() string {
				eps, err := h.reg.EndpointReport(context.Background(), h.runID)
				if err != nil {
					t.Fatal(err)
				}
				var out []string
				for _, e := range eps {
					s := e.Signature
					if e.Note != "" {
						s += " ?"
					}
					out = append(out, s)
				}
				return strings.Join(out, "; ")
			}
			if _, err := Resolve(context.Background(), h.reg, h.runID, ResolveOptions{RepoRoot: h.root}); err != nil {
				t.Fatal(err)
			}
			if got := names(); got != c.before {
				t.Fatalf("before: got %s, want %s", got, c.before)
			}
			h.write(c.file, strings.ReplaceAll(tree[c.file], c.from, c.to))
			h.incremental(IncrementalOptions{Resolve: true, Root: h.root})
			if got := names(); got != c.after {
				t.Errorf("after: got %s, want %s", got, c.after)
			}
		})
	}
}
