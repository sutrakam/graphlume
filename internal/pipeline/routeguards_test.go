package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// routeGuards indexes files and returns, per route, its guards in order as
// "scope name@file:line [confidence] -> target", target being the bound
// definition's name below its file or "-".
func routeGuards(t *testing.T, files map[string]string) map[string][]string {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, files)
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	eps, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	fqn := map[int64]string{}
	for _, s := range syms {
		fqn[s.ID] = s.FQN
	}
	out := map[string][]string{}
	for _, e := range eps {
		key := e.Signature
		if _, dup := out[key]; dup {
			key += " @" + e.FilePath
		}
		out[key] = nil
		for _, g := range e.Guards {
			if g.Confidence == model.ConfidenceExact {
				t.Errorf("a guard is exact: %+v", g)
			}
			target := "-"
			if g.GuardID != 0 {
				_, below, _ := strings.Cut(fqn[g.GuardID], ":")
				target = below
			}
			out[key] = append(out[key], g.Scope+" "+g.Name+"@"+g.FilePath+":"+itoa(g.Line)+" ["+string(g.Confidence)+"] -> "+target)
		}
	}
	return out
}

func wantGuards(t *testing.T, got map[string][]string, route string, want ...string) {
	t.Helper()
	g, ok := got[route]
	if !ok {
		var keys []string
		for k := range got {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		t.Fatalf("no route %q; routes: %s", route, strings.Join(keys, ", "))
	}
	if strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Fatalf("guards of %s:\n  %s\nwant:\n  %s", route, strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

// Rails runs ApplicationController's before_actions before the
// controller's own, and except: keeps a filter off the actions it names.
func TestRouteGuardsRailsBeforeActionsThroughTheSuperclass(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"config/routes.rb": `Rails.application.routes.draw do
  scope :api, defaults: { format: :json } do
    resources :articles, param: :slug, only: [:index, :destroy]
  end
end
`,
		"app/controllers/application_controller.rb": `class ApplicationController < ActionController::Base
  before_action :underscore_params!
  before_action :authenticate_user

  def underscore_params!
  end

  def authenticate_user
  end

  def authenticate_user!
  end
end
`,
		"app/controllers/articles_controller.rb": `class ArticlesController < ApplicationController
  before_action :authenticate_user!, except: [:index]

  def index
  end

  def destroy
  end
end
`,
	})
	wantGuards(t, got, "DELETE /api/articles/:slug",
		"controller underscore_params!@app/controllers/application_controller.rb:2 [medium] -> ApplicationController.underscore_params!",
		"controller authenticate_user@app/controllers/application_controller.rb:3 [medium] -> ApplicationController.authenticate_user",
		"controller authenticate_user!@app/controllers/articles_controller.rb:2 [high] -> ApplicationController.authenticate_user!",
	)
	// except: [:index] keeps authenticate_user! off the index action.
	wantGuards(t, got, "GET /api/articles",
		"controller underscore_params!@app/controllers/application_controller.rb:2 [medium] -> ApplicationController.underscore_params!",
		"controller authenticate_user@app/controllers/application_controller.rb:3 [medium] -> ApplicationController.authenticate_user",
	)
}

// Gin runs a group's Use middleware for the routes registered on it after
// the call, through the function the group is handed to; a group handed
// over before the Use does not get it.
func TestRouteGuardsGinUseReachesRoutesRegisteredAfterIt(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.22\n",
		"main.go": `package main

import (
	"github.com/gin-gonic/gin"
	"example.com/app/users"
)

func main() {
	r := gin.New()
	v1 := r.Group("/api")
	users.Anonymous(v1.Group("/users"))
	v1.Use(users.AuthMiddleware(true))
	users.Register(v1.Group("/user"))
	r.Run()
}
`,
		"users/routers.go": `package users

import "github.com/gin-gonic/gin"

func Anonymous(router *gin.RouterGroup) {
	router.POST("/login", Login)
}

func Register(router *gin.RouterGroup) {
	router.PUT("", Update)
}

func AuthMiddleware(auto401 bool) gin.HandlerFunc {
	return nil
}

func Login(c *gin.Context)  {}
func Update(c *gin.Context) {}
`,
	})
	wantGuards(t, got, "PUT /api/user",
		"group AuthMiddleware@main.go:12 [medium] -> AuthMiddleware",
	)
	wantGuards(t, got, "POST /api/users/login")
}

// gin-gonic realworld hello.go: `testAuth := r.Group("/api/ping")` hangs off
// r, not off `v1 := r.Group("/api")`, so v1.Use(AuthMiddleware) does not run
// for GET /api/ping although its path starts with /api. It was listed as two
// high guards of that route; only gin.Default()'s Logger and Recovery run.
// The route's func literal handler is bound, not "no handler recorded".
func TestRouteGuardsGinGroupUseCoversOnlyGroupsDerivedFromIt(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.22\n",
		"main.go": `package main

import (
	"github.com/gin-gonic/gin"
	"example.com/app/users"
)

func main() {
	r := gin.Default()
	v1 := r.Group("/api")
	v1.Use(users.AuthMiddleware(true))
	users.Register(v1.Group("/user"))
	admin := v1.Group("/admin")
	admin.GET("/stats", users.Stats)

	testAuth := r.Group("/api/ping")
	testAuth.GET("/", func(c *gin.Context) {
		c.JSON(200, gin.H{"message": "pong"})
	})
	r.Run()
}
`,
		"users/routers.go": `package users

import "github.com/gin-gonic/gin"

func Register(router *gin.RouterGroup) {
	router.PUT("", Update)
}

func AuthMiddleware(auto401 bool) gin.HandlerFunc {
	return nil
}

func Update(c *gin.Context) {}
func Stats(c *gin.Context)  {}
`,
	})
	wantGuards(t, got, "GET /api/ping",
		"global Logger@main.go:9 [high] -> -",
		"global Recovery@main.go:9 [high] -> -",
	)
	wantGuards(t, got, "GET /api/admin/stats",
		"global Logger@main.go:9 [high] -> -",
		"global Recovery@main.go:9 [high] -> -",
		"group AuthMiddleware@main.go:11 [high] -> AuthMiddleware",
	)
	wantGuards(t, got, "PUT /api/user",
		"global Logger@main.go:9 [medium] -> -",
		"global Recovery@main.go:9 [medium] -> -",
		"group AuthMiddleware@main.go:11 [medium] -> AuthMiddleware",
	)
}

// chi: r.Use inside a Route closure covers that closure's routes only, a
// sub-router's own Use covers its own routes, and r.With covers one route.
func TestRouteGuardsChiClosuresAndSubRouters(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"go.mod": "module example.com/rest\n\ngo 1.22\n",
		"main.go": `package main

import "github.com/go-chi/chi/v5"

func main() {
	r := chi.NewRouter()
	r.Use(RequestID)
	r.Route("/articles", func(r chi.Router) {
		r.With(paginate).Get("/", ListArticles)
		r.Route("/{articleID}", func(r chi.Router) {
			r.Use(ArticleCtx)
			r.Put("/", UpdateArticle)
		})
	})
	r.Mount("/admin", adminRouter())
}

func adminRouter() chi.Router {
	r := chi.NewRouter()
	r.Use(AdminOnly)
	r.Get("/accounts", Accounts)
	return r
}

func RequestID(next http.Handler) http.Handler  { return next }
func ArticleCtx(next http.Handler) http.Handler { return next }
func AdminOnly(next http.Handler) http.Handler  { return next }
func paginate(next http.Handler) http.Handler   { return next }
func ListArticles(w http.ResponseWriter, r *http.Request)  {}
func UpdateArticle(w http.ResponseWriter, r *http.Request) {}
func Accounts(w http.ResponseWriter, r *http.Request)      {}
`,
	})
	wantGuards(t, got, "PUT /articles/{articleID}",
		"global RequestID@main.go:7 [high] -> RequestID",
		"group ArticleCtx@main.go:11 [high] -> ArticleCtx",
	)
	wantGuards(t, got, "GET /articles",
		"global RequestID@main.go:7 [high] -> RequestID",
		"route paginate@main.go:9 [high] -> paginate",
	)
	// AdminOnly and ArticleCtx do not cross: the admin routes get the
	// router they are mounted on and their own.
	found := false
	for k := range got {
		if strings.Contains(k, "/accounts") {
			found = true
			wantGuards(t, got, k,
				"global RequestID@main.go:7 [medium] -> RequestID",
				"group AdminOnly@main.go:20 [high] -> AdminOnly",
			)
		}
	}
	if !found {
		t.Fatalf("no admin route in %v", got)
	}
}

// Laravel: a controller's $this->middleware('alias') runs the class the
// kernel maps the alias to; the provider's group runs for the file it loads.
func TestRouteGuardsLaravelAliasesGroupsAndProviders(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"routes/api.php": `<?php
Route::post('articles/{article}/favorite', 'FavoriteController@add');
Route::get('tags', 'TagController@index');
`,
		"app/Providers/RouteServiceProvider.php": `<?php
class RouteServiceProvider extends ServiceProvider
{
    protected function mapApiRoutes()
    {
        Route::prefix('api')
             ->middleware('api')
             ->group(base_path('routes/api.php'));
    }
}
`,
		"app/Http/Kernel.php": `<?php
class Kernel extends HttpKernel
{
    protected $middlewareGroups = [
        'api' => [
            'bindings',
        ],
    ];
    protected $routeMiddleware = [
        'bindings' => \Illuminate\Routing\Middleware\SubstituteBindings::class,
        'auth.api' => \App\Http\Middleware\AuthenticateWithJWT::class,
    ];
}
`,
		"app/Http/Middleware/AuthenticateWithJWT.php": `<?php
class AuthenticateWithJWT
{
    public function handle($request, Closure $next)
    {
        return $next($request);
    }
}
`,
		"app/Http/Controllers/FavoriteController.php": `<?php
class FavoriteController extends Controller
{
    public function __construct()
    {
        $this->middleware('auth.api');
    }

    public function add($article)
    {
    }
}
`,
		"app/Http/Controllers/TagController.php": `<?php
class TagController extends Controller
{
    public function index()
    {
    }
}
`,
	})
	wantGuards(t, got, "POST /api/articles/{article}/favorite",
		"group SubstituteBindings@app/Providers/RouteServiceProvider.php:7 [medium] -> -",
		"controller AuthenticateWithJWT@app/Http/Controllers/FavoriteController.php:6 [medium] -> AuthenticateWithJWT.handle",
	)
	wantGuards(t, got, "GET /api/tags",
		"group SubstituteBindings@app/Providers/RouteServiceProvider.php:7 [medium] -> -",
	)
}

// Express: app.use above the mount runs before the mounted routes, one
// below it does not; the route's own middleware runs last.
func TestRouteGuardsExpressAppUseAlongTheMount(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"src/main.ts": `import express from 'express';
import cors from 'cors';
import routes from './routes';
import { errorHandler } from './errors';

const app = express();
app.use(cors());
app.use(routes);
app.use(errorHandler);
app.listen(3000);
`,
		"src/errors.ts": `export function errorHandler(err, req, res, next) {}
`,
		"src/routes.ts": `import { Router } from 'express';
import { auth } from './auth';

const router = Router();
router.get('/tags', auth.optional, async (req, res) => { res.json([]); });
export default router;
`,
		"src/auth.ts": `export const auth = { optional: null };
`,
	})
	wantGuards(t, got, "GET /tags",
		"global cors@src/main.ts:7 [medium] -> -",
		"route optional@src/routes.ts:5 [high] -> -",
	)
}

// Nest: consumer.apply().forRoutes() covers the routes it names, by path and
// method, under the global prefix; a method it does not name is not covered.
func TestRouteGuardsNestForRoutesMatchesPathAndMethod(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"src/article/article.module.ts": `import { MiddlewareConsumer, Module, NestModule, RequestMethod } from '@nestjs/common';
import { AuthMiddleware } from '../user/auth.middleware';

@Module({})
export class ArticleModule implements NestModule {
  public configure(consumer: MiddlewareConsumer) {
    consumer
      .apply(AuthMiddleware)
      .forRoutes({path: 'articles/feed', method: RequestMethod.GET});
  }
}
`,
		"src/user/auth.middleware.ts": `import { NestMiddleware } from '@nestjs/common';

export class AuthMiddleware implements NestMiddleware {
  async use(req, res, next) {
    next();
  }
}
`,
		"src/article/article.controller.ts": `import { Controller, Get, Post } from '@nestjs/common';

@Controller('articles')
export class ArticleController {
  @Get('feed')
  async getFeed() {
    return [];
  }

  @Post('feed')
  async postFeed() {
    return [];
  }
}
`,
	})
	wantGuards(t, got, "GET /articles/feed",
		"group AuthMiddleware@src/article/article.module.ts:8 [medium] -> AuthMiddleware.use",
	)
	wantGuards(t, got, "POST /articles/feed")
}

// ASP.NET: [Authorize] on the controller covers its actions; an action's
// [AllowAnonymous] removes it; a global filter runs for every action.
func TestRouteGuardsASPNetAuthorizeAndAllowAnonymous(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"src/App/Program.cs": `var builder = WebApplication.CreateBuilder(args);
builder.Services.AddMvc(opt => { opt.Filters.Add<ValidatorActionFilter>(); });
var app = builder.Build();
app.Run();
`,
		"src/App/ValidatorActionFilter.cs": `public class ValidatorActionFilter : IActionFilter
{
    public void OnActionExecuting(ActionExecutingContext context) {}
}
`,
		"src/App/UserController.cs": `using Microsoft.AspNetCore.Mvc;

[Route("user")]
[Authorize]
public class UserController : ControllerBase
{
    [HttpGet]
    [AllowAnonymous]
    public string GetCurrent() => "";

    [HttpPut]
    public string UpdateUser() => "";
}
`,
	})
	wantGuards(t, got, "PUT /user",
		"global ValidatorActionFilter@src/App/Program.cs:2 [medium] -> ValidatorActionFilter.OnActionExecuting",
		"controller Authorize@src/App/UserController.cs:4 [high] -> -",
	)
	wantGuards(t, got, "GET /user",
		"global ValidatorActionFilter@src/App/Program.cs:2 [medium] -> ValidatorActionFilter.OnActionExecuting",
	)
}

// Phoenix: a scope's pipe_through runs its pipeline's plugs for that
// scope's routes only; a controller plug's when-clause names its actions.
func TestRouteGuardsPhoenixPipeThroughAndControllerPlugs(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"lib/app_web/router.ex": `defmodule AppWeb.Router do
  use AppWeb, :router

  pipeline :api do
    plug(:accepts, ["json"])
  end

  scope "/api", AppWeb do
    pipe_through(:api)
    post("/profiles/:username/follow", ProfileController, :follow)
  end

  scope "/", AppWeb do
    get("/health", ProfileController, :show)
  end
end
`,
		"lib/app_web/controllers/profile_controller.ex": `defmodule AppWeb.ProfileController do
  use AppWeb, :controller

  plug(Guardian.Plug.EnsureAuthenticated when action in [:follow])

  def follow(conn, _params), do: conn
  def show(conn, _params), do: conn
end
`,
	})
	wantGuards(t, got, "POST /api/profiles/:username/follow",
		"group accepts@lib/app_web/router.ex:5 [high] -> -",
		"controller EnsureAuthenticated@lib/app_web/controllers/profile_controller.ex:4 [high] -> -",
	)
	wantGuards(t, got, "GET /health")
}

// Sinatra: a before filter's pattern matches one route shape exactly.
func TestRouteGuardsSinatraBeforePatterns(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"app.rb": `require 'sinatra'

before '/p/:topic' do
  @readme = true
end

get '/p/:topic' do
  'topic'
end

get '/p/:topic/:article' do
  'article'
end
`,
	})
	wantGuards(t, got, "GET /p/:topic",
		"route before '/p/:topic'@app.rb:3 [high] -> -",
	)
	wantGuards(t, got, "GET /p/:topic/:article")
}

// DRF: REST_FRAMEWORK's default authentication runs for a view that does
// not set its own; permission_classes on the view runs too.
func TestRouteGuardsDRFDefaultsAndPermissionClasses(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"conduit/settings.py": `REST_FRAMEWORK = {
    'DEFAULT_AUTHENTICATION_CLASSES': (
        'conduit.apps.authentication.backends.JWTAuthentication',
    ),
}
`,
		"conduit/apps/authentication/backends.py": `from rest_framework import authentication


class JWTAuthentication(authentication.BaseAuthentication):
    def authenticate(self, request):
        return None
`,
		"conduit/apps/authentication/views.py": `from rest_framework.generics import RetrieveUpdateAPIView
from rest_framework.permissions import IsAuthenticated


class UserRetrieveUpdateAPIView(RetrieveUpdateAPIView):
    permission_classes = (IsAuthenticated,)

    def retrieve(self, request, *args, **kwargs):
        return None
`,
		"conduit/apps/authentication/urls.py": `from django.urls import path
from .views import UserRetrieveUpdateAPIView

urlpatterns = [
    path('user', UserRetrieveUpdateAPIView.as_view()),
]
`,
	})
	route := ""
	for k := range got {
		if strings.HasSuffix(k, "/user") {
			route = k
		}
	}
	if route == "" {
		t.Fatalf("no /user route in %v", got)
	}
	wantGuards(t, got, route,
		"global JWTAuthentication@conduit/settings.py:3 [medium] -> JWTAuthentication.authenticate",
		"controller IsAuthenticated@conduit/apps/authentication/views.py:6 [high] -> -",
	)
}

// Flask: the decorators between the route and the def wrap the handler;
// the JWT user loader runs for a route whose decorator asks for the user.
func TestRouteGuardsFlaskDecoratorsAndUserLoader(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"app/extensions.py": `from flask_jwt_extended import JWTManager
from app.utils import jwt_identity

jwt = JWTManager()
jwt.user_loader_callback_loader(jwt_identity)
`,
		"app/utils.py": `def jwt_identity(payload):
    return payload
`,
		"app/views.py": `from flask import Blueprint
from flask_jwt_extended import jwt_required

blueprint = Blueprint('user', __name__)


@blueprint.route('/api/user', methods=('PUT',))
@jwt_required
def update_user():
    return None


@blueprint.route('/api/ping')
def ping():
    return None
`,
	})
	wantGuards(t, got, "PUT /api/user",
		"route jwt_required@app/views.py:8 [high] -> -",
		"global jwt_identity@app/extensions.py:5 [medium] -> jwt_identity",
	)
	wantGuards(t, got, "GET /api/ping")
}

// gRPC: grpc.UnaryInterceptor on the server a service is registered on runs
// for the service's unary rpcs, StreamInterceptor for its streaming ones.
func TestRouteGuardsGRPCInterceptorsByStreaming(t *testing.T) {
	got := routeGuards(t, map[string]string{
		"go.mod": "module example.com/echo\n\ngo 1.22\n",
		"proto/echo.proto": `syntax = "proto3";
package echo;

service Echo {
  rpc UnaryEcho(EchoRequest) returns (EchoResponse) {}
  rpc ServerStreamingEcho(EchoRequest) returns (stream EchoResponse) {}
}
`,
		"server/main.go": `package main

import "google.golang.org/grpc"

func unaryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
	return h(ctx, req)
}

func streamInterceptor(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, h grpc.StreamHandler) error {
	return h(srv, ss)
}

func main() {
	s := grpc.NewServer(grpc.UnaryInterceptor(unaryInterceptor), grpc.StreamInterceptor(streamInterceptor))
	pb.RegisterEchoServer(s, &server{})
}
`,
	})
	wantGuards(t, got, "RPC /Echo/UnaryEcho",
		"global unaryInterceptor@server/main.go:14 [medium] -> unaryInterceptor",
	)
	wantGuards(t, got, "RPC /Echo/ServerStreamingEcho",
		"global streamInterceptor@server/main.go:14 [medium] -> streamInterceptor",
	)
}

// Two programs register one proto service, each with its own interceptor,
// and nothing binds the route to either implementation: each interceptor runs
// only on its own server, so neither is listed as a global guard of the route
// and both are scoped server.
func TestRouteGuardsGRPCInterceptorsOfSeveralProgramsAreNotOneChain(t *testing.T) {
	got := routeGuards(t, grpcTwoPrograms(true))
	wantGuards(t, got, "RPC /Echo/UnaryEcho",
		"server unaryInterceptor@interceptor/server/main.go:10 [medium] -> unaryInterceptor",
		"server unaryInterceptor@metadata/server/main.go:10 [medium] -> unaryInterceptor",
	)
}

// When the route's handler is bound to one program's implementation, only
// that program's server applies: the other program's interceptor is not a
// guard of the route at all.
func TestRouteGuardsGRPCInterceptorsFollowTheBoundHandler(t *testing.T) {
	got := routeGuards(t, grpcTwoPrograms(false))
	wantGuards(t, got, "RPC /Echo/UnaryEcho",
		"global unaryInterceptor@interceptor/server/main.go:10 [medium] -> unaryInterceptor",
	)
}

// grpcTwoPrograms is two example servers registering Echo. With both, each
// program implements UnaryEcho; without, only the interceptor one does.
func grpcTwoPrograms(both bool) map[string]string {
	prog := func(impl bool) string {
		src := `package main

import "google.golang.org/grpc"

func unaryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
	return h(ctx, req)
}

func main() {
	s := grpc.NewServer(grpc.UnaryInterceptor(unaryInterceptor))
	pb.RegisterEchoServer(s, &server{})
}

type server struct{ pb.UnimplementedEchoServer }
`
		if impl {
			src += `
func (s *server) UnaryEcho(ctx context.Context, in *pb.EchoRequest) (*pb.EchoResponse, error) {
	return &pb.EchoResponse{Message: in.Message}, nil
}
`
		}
		return src
	}
	return map[string]string{
		"go.mod": "module example.com/echo\n\ngo 1.22\n",
		"proto/echo.proto": `syntax = "proto3";
package echo;

service Echo {
  rpc UnaryEcho(EchoRequest) returns (EchoResponse) {}
}
`,
		"interceptor/server/main.go": prog(true),
		"metadata/server/main.go":    prog(both),
	}
}

// The pass replaces its rows: a guard removed from the source is gone after
// the next resolve, and the edge to a guard the repository defines goes too.
func TestRouteGuardsAreReplacedEachRun(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.22\n",
		"main.go": `package main

import "github.com/go-chi/chi/v5"

func main() {
	r := chi.NewRouter()
	r.Use(Auth)
	r.Get("/me", Me)
}

func Auth(next http.Handler) http.Handler       { return next }
func Me(w http.ResponseWriter, r *http.Request) {}
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	rows, err := reg.RouteGuards(ctx, runID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %v, %v", rows, err)
	}
	edges := guardEdges(t, reg, runID)
	if len(edges) != 1 {
		t.Fatalf("guard edges = %d, want 1", len(edges))
	}
	if _, err := reg.ReplaceRouteGuards(ctx, runID, nil); err != nil {
		t.Fatal(err)
	}
	rows, _ = reg.RouteGuards(ctx, runID)
	if len(rows) != 0 || len(guardEdges(t, reg, runID)) != 0 {
		t.Fatalf("rows %d and edges remain after an empty replace", len(rows))
	}
}

func guardEdges(t *testing.T, reg *registry.Registry, runID int64) []model.Edge {
	t.Helper()
	edges, err := reg.Edges(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []model.Edge
	for _, e := range edges {
		if strings.HasPrefix(e.Evidence.Detail, registry.GuardDetail) {
			out = append(out, e)
		}
	}
	return out
}
