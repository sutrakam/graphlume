package pipeline

var laravelStyles = []routeStyle{
	{name: "literal", src: `== routes/web.php
<?php
use Illuminate\Support\Facades\Route;
Route::get('/a', [UserController::class, 'index']);
Route::post('b/{id}', 'UserController@store');
Route::get('/c', function () { return 'x'; });
Route::get('/d', fn () => 'x')->name('d');
Route::put('/e', Invokable::class);
`, want: "GET /a; POST /b/{id}; GET /c; GET /d; PUT /e"},
	{name: "several methods", src: `== routes/web.php
<?php
Route::match(['get', 'post'], '/a', [C::class, 'a']);
Route::any('/b', [C::class, 'b']);
Route::view('/c', 'welcome');
Route::redirect('/here', '/there');
`, want: "GET /a; POST /a; ANY /b; GET /c; ANY /here"},
	{name: "groups", src: `== routes/web.php
<?php
Route::prefix('admin')->group(function () {
    Route::get('/users', [C::class, 'a']);
    Route::prefix('in')->middleware('x')->group(function () {
        Route::get('y', [C::class, 'b']);
    });
});
Route::middleware(['auth'])->prefix('/m')->name('m.')->group(function () {
    Route::get('/z', [C::class, 'c']);
});
Route::group(['prefix' => 'old', 'middleware' => 'auth'], function () {
    Route::get('w', [C::class, 'd']);
});
Route::controller(OrderController::class)->prefix('orders')->group(function () {
    Route::get('/{id}', 'show');
});
Route::middleware('x')->get('/v', [C::class, 'e']);
Route::prefix('p')->get('/q', [C::class, 'f']);
`, want: "GET /admin/users; GET /admin/in/y; GET /m/z; GET /old/w; GET /orders/{id}; GET /v; GET /p/q"},
	{name: "resources", src: `== routes/web.php
<?php
Route::resource('photos', PhotoController::class)->only(['index', 'show']);
Route::apiResource('posts', PostController::class)->except(['update', 'destroy']);
Route::resource('photos.comments', CommentController::class)->only(['show']);
Route::apiResources(['tags' => TagController::class]);
`, want: "GET /photos; GET /photos/{photo}; GET /posts; POST /posts; GET /posts/{post}; GET /photos/{photo}/comments/{comment}; GET /tags; POST /tags; GET /tags/{tag}; PUT /tags/{tag}; PATCH /tags/{tag}; DELETE /tags/{tag}"},
	{name: "singleton", src: `== routes/web.php
<?php
Route::singleton('profile', ProfileController::class);
`, want: "GET /profile; GET /profile/edit; PUT /profile; PATCH /profile"},
	{name: "variables and constants", src: `== routes/web.php
<?php
$prefix = 'admin';
const BASE = 'base';
Route::prefix($prefix)->group(function () {
    Route::get('/a', [C::class, 'a']);
});
Route::get("$prefix/b", [C::class, 'b']);
Route::get(BASE . '/c', [C::class, 'c']);
Route::get(Paths::USERS, [C::class, 'd']);
== app/Paths.php
<?php
class Paths { const USERS = 'users'; }
`, want: "GET /admin/a; GET /admin/b; GET /base/c; GET /users"},
	{name: "api file, new skeleton", src: `== bootstrap/app.php
<?php
use Illuminate\Foundation\Application;
return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        web: __DIR__.'/../routes/web.php',
        api: __DIR__.'/../routes/api.php',
        commands: __DIR__.'/../routes/console.php',
    )->create();
== routes/api.php
<?php
Route::get('/user', fn () => 'x')->middleware('auth:sanctum');
Route::apiResource('posts', PostController::class)->only('index');
== routes/web.php
<?php
Route::get('/', fn () => view('welcome'));
`, want: "GET /api/user; GET /api/posts; GET /"},
	{name: "api file, chosen prefix", src: `== bootstrap/app.php
<?php
return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        api: __DIR__.'/../routes/api.php',
        apiPrefix: 'api/v1',
    )->create();
== routes/api.php
<?php
Route::get('/user', fn () => 'x');
`, want: "GET /api/v1/user"},
	{name: "api file, route provider", src: `== app/Providers/RouteServiceProvider.php
<?php
class RouteServiceProvider extends ServiceProvider {
    public function boot() {
        $this->routes(function () {
            Route::middleware('api')
                ->prefix('api')
                ->group(base_path('routes/api.php'));
            Route::middleware('web')
                ->group(base_path('routes/web.php'));
        });
    }
}
== routes/api.php
<?php
Route::get('/user', fn () => 'x');
== routes/web.php
<?php
Route::get('/home', fn () => 'x');
`, want: "GET /api/user; GET /home"},
	{name: "group files", src: `== routes/web.php
<?php
Route::prefix('admin')->group(base_path('routes/admin.php'));
Route::prefix('shop')->group(__DIR__.'/shop.php');
require __DIR__.'/auth.php';
== routes/admin.php
<?php
Route::get('/a', [C::class, 'a']);
== routes/shop.php
<?php
Route::get('/b', [C::class, 'b']);
== routes/auth.php
<?php
Route::get('/login', [C::class, 'c']);
`, want: "GET /admin/a; GET /shop/b; GET /login"},
}

const fastapiHead = "from fastapi import FastAPI, APIRouter\n"

var fastapiStyles = []routeStyle{
	{name: "decorators", src: "== main.py\n" + fastapiHead + `
app = FastAPI()

@app.get("/a")
async def a(): ...

@app.post(
    "/b/{id}",
    status_code=201,
)
def b(id: int): ...

@app.api_route("/c", methods=["GET", "POST"])
def c(): ...

@app.websocket("/ws")
async def ws(s): ...

@app.get(path="/d")
def d(): ...
`, want: "GET /a; POST /b/{id}; GET /c; POST /c; WS /ws; GET /d"},
	{name: "added routes", src: "== main.py\n" + fastapiHead + `
app = FastAPI()
def a(): ...
app.add_api_route("/a", a)
app.add_api_route("/b", a, methods=["PUT"])
app.add_api_websocket_route("/ws", a)
`, want: "GET /a; PUT /b; WS /ws"},
	{name: "router prefix", src: "== main.py\n" + fastapiHead + `
P = "/users"
app = FastAPI()
router = APIRouter(prefix=P, tags=["x"])

@router.get("/{id}")
def a(): ...

@router.get("")
def b(): ...

app.include_router(router, prefix="/api")
`, want: "GET /api/users/{id}; GET /api/users"},
	{name: "routers three files deep", src: "== app/main.py\n" + fastapiHead + `from app.api.api import api_router
from app.core import API

app = FastAPI()
app.include_router(api_router, prefix=API)
== app/core.py
API = "/api/v1"
== app/api/api.py
from fastapi import APIRouter
from app.api.endpoints import users, items as things
api_router = APIRouter()
api_router.include_router(users.router, prefix="/users", tags=["users"])
api_router.include_router(things.router)
== app/api/endpoints/users.py
from fastapi import APIRouter
router = APIRouter()

@router.get("/{id}")
def show(id: int): ...
== app/api/endpoints/items.py
from fastapi import APIRouter
router = APIRouter(prefix="/items")

@router.post("/")
def make(): ...
== app/__init__.py
== app/api/__init__.py
== app/api/endpoints/__init__.py
`, want: "GET /api/v1/users/{id}; POST /api/v1/items"},
	{name: "constants from another file", src: "== main.py\n" + fastapiHead + `from paths import USERS
import paths
app = FastAPI()

@app.get(USERS)
def a(): ...

@app.get(f"{paths.ORDERS}/{{id}}")
def b(): ...
== paths.py
USERS = "/users"
ORDERS = "/orders"
`, want: "GET /users; GET /orders/{id}"},
	{name: "mounted app", src: "== main.py\n" + fastapiHead + `
app = FastAPI()
sub = FastAPI()

@sub.get("/x")
def a(): ...

app.mount("/sub", sub)
`, want: "GET /sub/x"},
	{name: "class based", src: "== main.py\n" + fastapiHead + `from fastapi_utils.cbv import cbv
router = APIRouter(prefix="/c")

@cbv(router)
class Items:
    @router.get("/x")
    def x(self): ...

app = FastAPI()
app.include_router(router)
`, want: "GET /c/x"},
	{name: "settings prefix", src: "== main.py\n" + fastapiHead + `from config import settings
app = FastAPI()
router = APIRouter()

@router.get("/x")
def a(): ...

app.include_router(router, prefix=settings.API_V1_STR)
== config.py
from pydantic_settings import BaseSettings
class Settings(BaseSettings):
    API_V1_STR: str = "/api/v1"
settings = Settings()
`, want: "GET /…/x ?"},
}

const flaskHead = "from flask import Flask, Blueprint\nfrom flask.views import MethodView, View\n"

var flaskStyles = []routeStyle{
	{name: "decorators", src: "== app.py\n" + flaskHead + `
app = Flask(__name__)

@app.route("/a")
def a(): ...

@app.route("/b/<int:id>", methods=["GET", "POST"])
def b(id): ...

@app.get("/c")
@app.post("/d")
def c(): ...

@app.route("/e", methods=("PUT",))
def e(): ...
`, want: "GET /a; GET /b/<int:id>; POST /b/<int:id>; GET /c; POST /d; PUT /e"},
	{name: "url rules", src: "== app.py\n" + flaskHead + `
app = Flask(__name__)
def a(): ...
app.add_url_rule("/a", view_func=a)
app.add_url_rule("/b", "b", a, methods=["DELETE"])
`, want: "GET /a; DELETE /b"},
	{name: "method views", src: "== app.py\n" + flaskHead + `
app = Flask(__name__)
class UserAPI(MethodView):
    def get(self, id): ...
    def patch(self, id): ...
app.add_url_rule("/users/<id>", view_func=UserAPI.as_view("user"))
class Plain(View):
    methods = ["GET", "POST"]
    def dispatch_request(self): ...
app.add_url_rule("/plain", view_func=Plain.as_view("plain"))
`, want: "GET /users/<id>; PATCH /users/<id>; GET /plain; POST /plain"},
	{name: "blueprint", src: "== app.py\n" + flaskHead + `
P = "/users"
bp = Blueprint("users", __name__, url_prefix=P)

@bp.route("/")
def a(): ...

@bp.route("/<id>")
def b(id): ...

app = Flask(__name__)
app.register_blueprint(bp)
`, want: "GET /users; GET /users/<id>"},
	{name: "blueprints in other files", src: "== app/__init__.py\n" + flaskHead + `
def create_app():
    app = Flask(__name__)
    from .users import bp as users_bp
    from . import orders
    app.register_blueprint(users_bp, url_prefix="/api/users")
    app.register_blueprint(orders.bp)
    return app
== app/users.py
from flask import Blueprint
bp = Blueprint("users", __name__, url_prefix="/replaced")

@bp.route("/<id>")
def show(id): ...
== app/orders.py
from flask import Blueprint
bp = Blueprint("orders", __name__, url_prefix="/orders")

@bp.get("/all")
def all(): ...
`, want: "GET /api/users/<id>; GET /orders/all"},
	{name: "nested blueprints", src: "== app.py\n" + flaskHead + `
parent = Blueprint("parent", __name__, url_prefix="/parent")
child = Blueprint("child", __name__, url_prefix="/child")

@child.route("/x")
def x(): ...

parent.register_blueprint(child)
app = Flask(__name__)
app.register_blueprint(parent)
`, want: "GET /parent/child/x"},
	{name: "constants", src: "== app.py\n" + flaskHead + `from paths import USERS
A = "/a"
app = Flask(__name__)

@app.route(A + "/x")
def a(): ...

@app.route(USERS)
def b(): ...
== paths.py
USERS = "/users"
`, want: "GET /a/x; GET /users"},
}

const djangoHead = "from django.urls import path, re_path, include\nfrom . import views\n"

var djangoStyles = []routeStyle{
	{name: "literal", src: "== a/__init__.py\n== a/urls.py\n" + djangoHead + `
urlpatterns = [
    path("", views.index),
    path("a/", views.a, name="a"),
    path("b/<int:pk>/", views.B.as_view()),
    re_path(r"^c/(?P<y>[0-9]{4})/$", views.c),
]
`, want: "ANY /; ANY /a/; ANY /b/<int:pk>/; ANY /c/{y}/"},
	{name: "include by name", src: `== p/__init__.py
== p/urls.py
from django.contrib import admin
from django.urls import path, include
urlpatterns = [
    path("api/", include("q.urls")),
    path("ns/", include(("r.urls", "r"), namespace="r")),
]
== q/__init__.py
== q/urls.py
` + djangoHead + `
urlpatterns = [path("x/", views.x)]
== r/__init__.py
== r/urls.py
` + djangoHead + `
urlpatterns = [path("y/", views.y)]
`, want: "ANY /api/x/; ANY /ns/y/"},
	{name: "include a list", src: "== a/__init__.py\n== a/urls.py\n" + djangoHead + `
extra = [
    path("reports/", views.r),
    path("charge/", views.c),
]
urlpatterns = [
    path("credit/", include(extra)),
    path("in/", include([
        path("z/", views.z),
    ])),
]
`, want: "ANY /credit/reports/; ANY /credit/charge/; ANY /in/z/"},
	{name: "added patterns", src: "== a/__init__.py\n== a/urls.py\n" + djangoHead + `
urlpatterns = [
    path("a/", views.a),
]
urlpatterns += [
    path("b/", views.b),
]
urlpatterns.append(path("c/", views.c))
`, want: "ANY /a/; ANY /b/; ANY /c/"},
	{name: "constants", src: "== a/__init__.py\n== a/urls.py\n" + djangoHead + `
API = "api/"
urlpatterns = [
    path(API, views.a),
    path(f"{API}b/", views.b),
    path(API + "c/", views.c),
    path(settings.ADMIN, views.d),
]
`, want: "ANY /api/; ANY /api/b/; ANY /api/c/; ANY /… ?"},
	{name: "language prefix", src: "== a/__init__.py\n== a/urls.py\n" + djangoHead + `from django.conf.urls.i18n import i18n_patterns
urlpatterns = i18n_patterns(
    path("about/", views.about),
)
`, want: "ANY /…/about/ ?"},
	{name: "rest router", src: `== a/__init__.py
== a/urls.py
from django.urls import path, include
from rest_framework import routers
from . import views
router = routers.DefaultRouter()
router.register(r"users", views.UserViewSet)
urlpatterns = [path("api/", include(router.urls))]
== a/views.py
from rest_framework import viewsets
class UserViewSet(viewsets.ReadOnlyModelViewSet):
    queryset = User.objects.all()
`, want: "GET /api/users/; GET /api/users/{pk}/"},
}

const springImports = "import org.springframework.web.bind.annotation.*;\n"

var springStyles = []routeStyle{
	{name: "literal", src: "== A.java\npackage a;\n" + springImports + `
@RestController
@RequestMapping("/api")
public class A {
    @GetMapping("/a")
    public String a() { return ""; }
    @PostMapping(value = "/b/{id}", consumes = "application/json")
    public String b() { return ""; }
    @RequestMapping(path = "/c", method = RequestMethod.PUT)
    public String c() { return ""; }
    @RequestMapping("/d")
    public String d() { return ""; }
    @DeleteMapping
    public void e() { }
}
`, want: "GET /api/a; POST /api/b/{id}; PUT /api/c; ANY /api/d; DELETE /api"},
	{name: "several paths and methods", src: "== A.java\npackage a;\n" + springImports + `
@RestController
@RequestMapping({"/x", "/y"})
public class A {
    @GetMapping({"/a", "/b"})
    public String a() { return ""; }
    @RequestMapping(value = "/c", method = {RequestMethod.GET, RequestMethod.POST})
    public String c() { return ""; }
}
`, want: "GET /x/a; GET /x/b; GET /y/a; GET /y/b; GET /x/c; POST /x/c; GET /y/c; POST /y/c"},
	{name: "constants", src: "== a/A.java\npackage a;\n" + springImports + `import a.other.Urls;
import static a.other.Urls.ORDERS;

@RestController
@RequestMapping(Paths.BASE + "/v1")
public class A {
    private static final String OWN = "/own";
    @GetMapping(OWN)
    public String a() { return ""; }
    @GetMapping(Urls.USERS)
    public String b() { return ""; }
    @GetMapping(ORDERS + "/{id}")
    public String c() { return ""; }
}
== a/Paths.java
package a;
final class Paths {
    static final String BASE = "/api";
}
== a/other/Urls.java
package a.other;
public interface Urls {
    String ROOT = "/r";
    String USERS = ROOT + "/users";
    String ORDERS = "/orders";
}
`, want: "GET /api/v1/own; GET /api/v1/r/users; GET /api/v1/orders/{id}"},
	{name: "kotlin", src: "== a/A.kt\npackage a\nimport org.springframework.web.bind.annotation.*\nimport a.other.Urls" + `
@RestController
@RequestMapping(BASE)
class A {
    @GetMapping("/a")
    fun a() = ""
    @RequestMapping("/b", method = [RequestMethod.GET, RequestMethod.POST])
    fun b() = ""
    @GetMapping(Urls.USERS)
    fun c() = ""
}
== a/P.kt
package a
const val BASE = "/api"
== a/other/Urls.kt
package a.other
object Urls {
    const val USERS = "/users"
}
`, want: "GET /api/a; GET /api/b; POST /api/b; GET /api/users"},
	{name: "mapping on an interface", src: "== a/Api.java\npackage a;\n" + springImports + `
@RequestMapping("/api")
public interface Api {
    @GetMapping("/a")
    String a();
}
== a/Impl.java
package a;
` + springImports + `
@RestController
public class Impl implements Api {
    @Override
    public String a() { return ""; }
}
`, want: "GET /api/a"},
	{name: "router functions", src: `== a/R.java
package a;
import org.springframework.web.reactive.function.server.*;
import static org.springframework.web.reactive.function.server.RouterFunctions.route;
import static org.springframework.web.reactive.function.server.RequestPredicates.*;
@Configuration
public class R {
    @Bean
    RouterFunction<ServerResponse> one(H h) {
        return route()
            .GET("/a", h::a)
            .POST("/b", accept(APPLICATION_JSON), h::b)
            .path("/p", b -> b
                .GET("/c", h::c))
            .build();
    }
    @Bean
    RouterFunction<ServerResponse> two(H h) {
        return route(GET("/d"), h::d).andRoute(DELETE("/e").and(accept(APPLICATION_JSON)), h::e);
    }
    @Bean
    RouterFunction<ServerResponse> three(H h) {
        return nest(path("/n"), route(GET("/f"), h::f));
    }
}
`, want: "GET /a; POST /b; GET /p/c; GET /d; DELETE /e; GET /n/f"},
	{name: "kotlin router", src: `== a/R.kt
package a
import org.springframework.web.reactive.function.server.router
@Configuration
class R {
    @Bean
    fun routes(h: H) = router {
        GET("/a", h::a)
        "/api".nest {
            POST("/b", h::b)
            GET("/c") { ok().build() }
        }
    }
}
`, want: "GET /a; POST /api/b; GET /api/c"},
	{name: "constant not found", src: "== A.java\npackage a;\n" + springImports + `
@RestController
@RequestMapping(Missing.BASE)
public class A {
    @GetMapping("/a")
    public String a() { return ""; }
}
`, want: "GET /…/a ?"},
}
