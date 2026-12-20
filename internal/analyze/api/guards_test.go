package api

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// declNames lists the declarations of a file as "scope class.method name"
// with only/except, in source order.
func declNames(g GuardFile) []string {
	var out []string
	for _, d := range g.Decls {
		s := d.Scope + " " + d.Class
		if d.Method != "" {
			s += "." + d.Method
		}
		s += " " + d.Name
		if len(d.Only) > 0 {
			s += " only=" + strings.Join(d.Only, ",")
		}
		if len(d.Except) > 0 {
			s += " except=" + strings.Join(d.Except, ",")
		}
		if d.Skip {
			s += " skip"
		}
		if d.Pattern != "" {
			s += " pattern=" + d.Pattern
		}
		if d.From > 0 {
			s += " lines=" + strconv.Itoa(d.From) + "-" + strconv.Itoa(d.To)
		}
		if d.Var != "" {
			s += " var=" + d.Var
		}
		out = append(out, s)
	}
	return out
}

func wantDecls(t *testing.T, got GuardFile, want ...string) {
	t.Helper()
	g := declNames(got)
	if !slices.Equal(g, want) {
		t.Fatalf("declarations:\n  %s\nwant:\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestRailsFiltersReadWithOptionsAndSkips(t *testing.T) {
	g := ReadGuards("app/controllers/articles_controller.rb", []byte(`class ArticlesController < ApplicationController
  before_action :authenticate_user!, except: [:index, :show]
  before_action :find, :load, only: %i[update destroy]
  skip_before_action :verify_authenticity_token
  around_action :wrap, if: :admin?

  def index
  end
end
`))
	if c, ok := g.Class("ArticlesController"); !ok || c.Super != "ApplicationController" || c.End != 9 {
		t.Fatalf("class = %+v", g.Classes)
	}
	wantDecls(t, g,
		"controller ArticlesController authenticate_user! except=index,show",
		"controller ArticlesController find only=update,destroy",
		"controller ArticlesController load only=update,destroy",
		"controller ArticlesController verify_authenticity_token skip",
		"controller ArticlesController wrap",
	)
	if g.Decls[4].Cond != "if: :admin?" {
		t.Errorf("cond = %q", g.Decls[4].Cond)
	}
}

func TestSinatraBeforeFiltersKeepTheirPattern(t *testing.T) {
	g := ReadGuards("app.rb", []byte(`require 'sinatra'
configure :production do
  use Rack::Cache
  before do
    cache_control :public
  end
end

before '/p/:topic' do
  @t = 1
end

get '/p/:topic' do
end
`))
	wantDecls(t, g,
		"global  Cache",
		"global  before filter",
		"route  before '/p/:topic' pattern=/p/:topic",
	)
	if g.Decls[0].Cond != "configure :production" || g.Decls[2].Cond != "" {
		t.Errorf("conds = %q, %q", g.Decls[0].Cond, g.Decls[2].Cond)
	}
}

func TestLaravelControllerMiddlewareAndKernel(t *testing.T) {
	g := ReadGuards("app/Http/Controllers/FavoriteController.php", []byte(`<?php
class FavoriteController extends ApiController
{
    public function __construct()
    {
        $this->middleware('auth.api');
        $this->middleware(['throttle:60,1', 'verified'])->only(['add']);
    }
}
`))
	wantDecls(t, g,
		"controller FavoriteController auth.api",
		"controller FavoriteController throttle:60,1 only=add",
		"controller FavoriteController verified only=add",
	)
	k := ReadLaravelKernel(`<?php
class Kernel extends HttpKernel
{
    protected $middleware = [
        \App\Http\Middleware\TrimStrings::class,
    ];
    protected $middlewareGroups = [
        'api' => [
            'cors',
            'bindings',
        ],
    ];
    protected $routeMiddleware = [
        'auth.api' => \App\Http\Middleware\AuthenticateWithJWT::class,
    ];
}
`)
	if k.Aliases["auth.api"] != "AuthenticateWithJWT" || len(k.Global) != 1 || k.Global[0].Name != "TrimStrings" {
		t.Fatalf("kernel = %+v", k)
	}
	if got := k.Groups["api"]; len(got) != 2 || got[0].Name != "cors" || got[1].Name != "bindings" {
		t.Fatalf("api group = %+v", got)
	}
}

func TestLaravelRouteGroupsAndProviderFiles(t *testing.T) {
	g := ReadGuards("routes/api.php", []byte(`<?php
Route::middleware('auth:api')->group(function () {
    Route::get('user', 'UserController@show');
});
Route::get('open', 'OpenController@show')->middleware('throttle');
`))
	wantDecls(t, g,
		"group  auth:api lines=2-4",
		"route  throttle lines=5-5",
	)
	p := ReadGuards("app/Providers/RouteServiceProvider.php", []byte(`<?php
class RouteServiceProvider extends ServiceProvider
{
    protected function mapApiRoutes()
    {
        Route::prefix('api')
             ->middleware('api')
             ->group(base_path('routes/api.php'));
    }
}
`))
	wantDecls(t, p, "group  api pattern=file:routes/api.php")
}

func TestSymfonyIsGrantedOnClassAndMethod(t *testing.T) {
	g := ReadGuards("src/Controller/Admin/BlogController.php", []byte(`<?php
#[Route('/admin/post')]
#[IsGranted(User::ROLE_ADMIN)]
final class BlogController extends AbstractController
{
    #[Route('/new', name: 'admin_post_new')]
    public function new(): Response {}

    #[IsGranted('edit', subject: 'post')]
    #[Route('/{id}/edit')]
    public function edit(): Response {}
}
`))
	wantDecls(t, g,
		"controller BlogController IsGranted",
		"route BlogController.edit IsGranted",
	)
}

func TestSpringModelAttributesInterceptorsAndPreAuthorize(t *testing.T) {
	g := ReadGuards("PetController.java", []byte(`@Controller
@PreAuthorize("hasRole('USER')")
class PetController {
	@ModelAttribute("types")
	public Collection<PetType> populatePetTypes() { return null; }

	@InitBinder("owner")
	public void initOwnerBinder(WebDataBinder b) {}

	@Secured("ROLE_ADMIN")
	@GetMapping("/pets/new")
	public String initCreationForm() { return ""; }
}
`))
	wantDecls(t, g,
		"controller PetController @PreAuthorize",
		"controller PetController populatePetTypes",
		"controller PetController initOwnerBinder",
		"route PetController.initCreationForm @Secured",
	)
	c := ReadGuards("WebConfiguration.java", []byte(`public class WebConfiguration implements WebMvcConfigurer {
	@Override
	public void addInterceptors(InterceptorRegistry registry) {
		LocaleChangeInterceptor interceptor = new LocaleChangeInterceptor();
		registry.addInterceptor(interceptor);
		registry.addInterceptor(new AuthInterceptor()).addPathPatterns("/api/**");
	}
}
`))
	wantDecls(t, c,
		"global  LocaleChangeInterceptor",
		"global  AuthInterceptor pattern=/api/**",
	)
}

func TestASPNetAttributesGlobalsAndMinimalGroups(t *testing.T) {
	g := ReadGuards("UserController.cs", []byte(`namespace Conduit;

[Route("user")]
[Authorize(AuthenticationSchemes = JwtIssuerOptions.Schemes)]
public class UserController(IMediator mediator)
{
    [HttpGet]
    [AllowAnonymous]
    public ValueTask<UserEnvelope> GetCurrent(CancellationToken ct) => null;

    [HttpPut, ServiceFilter(typeof(AuditFilter))]
    public ValueTask<UserEnvelope> UpdateUser(Edit.Command c) => null;
}
`))
	wantDecls(t, g,
		"controller UserController Authorize",
		"route UserController.GetCurrent Authorize skip",
		"route UserController.UpdateUser AuditFilter",
	)
	p := ReadGuards("Program.cs", []byte(`builder.Services.AddMvc(opt => {
    opt.Filters.Add<ValidatorActionFilter>();
});
var app = builder.Build();
app.UseMiddleware<ErrorHandlingMiddleware>();
app.UseAuthorization();
`))
	wantDecls(t, p,
		"global  ValidatorActionFilter",
		"global  ErrorHandlingMiddleware",
		"global  UseAuthorization",
	)
	m := ReadGuards("TodoApi.cs", []byte(`public static class TodoApi
{
    public static RouteGroupBuilder MapTodos(this IEndpointRouteBuilder routes)
    {
        var group = routes.MapGroup("/todos");
        group.WithTags("Todos");
        group.RequireAuthorization(pb => pb.RequireCurrentUser());
        group.MapGet("/", async (TodoDbContext db) => { return 1; });
        group.MapPost("/", async (TodoDbContext db) => { return 1; }).AddEndpointFilter<AuditFilter>();
        return group;
    }
}
`))
	wantDecls(t, m,
		"group  RequireAuthorization var=group",
		"route  AuditFilter lines=9-9",
	)
}

func TestNestGuardsAndConsumerForRoutes(t *testing.T) {
	g := ReadGuards("article.controller.ts", []byte(`@UseGuards(AuthGuard)
@Controller('articles')
export class ArticleController {
  @UseInterceptors(LoggingInterceptor, CacheInterceptor)
  @Get('feed')
  async getFeed(@User('id') userId: number) {
    return 1;
  }
}
`))
	wantDecls(t, g,
		"controller ArticleController AuthGuard",
		"route ArticleController.getFeed LoggingInterceptor",
		"route ArticleController.getFeed CacheInterceptor",
	)
	m := ReadGuards("article.module.ts", []byte(`export class ArticleModule implements NestModule {
  public configure(consumer: MiddlewareConsumer) {
    consumer
      .apply(AuthMiddleware)
      .forRoutes(
        {path: 'articles/feed', method: RequestMethod.GET},
        'tags',
        ProfileController);
  }
}
`))
	wantDecls(t, m,
		"group  AuthMiddleware pattern=path:GET articles/feed",
		"group  AuthMiddleware pattern=path:ANY tags",
		"group  AuthMiddleware pattern=class:ProfileController",
	)
}

func TestFastifyHooksCoverTheirPlugin(t *testing.T) {
	g := ReadGuards("routes/admin.js", []byte(`module.exports = async function (fastify, opts) {
  const { authorize } = fastify
  fastify.addHook('onRequest', authorize)
  fastify.route({
    method: 'PUT',
    path: '/redirect',
    onRequest: csrfProtection,
    handler: onPut
  })
}
`))
	wantDecls(t, g,
		"group  authorize lines=3-10 var=fastify",
		"route  csrfProtection var=option",
	)
}

func TestPythonDecoratorsPermissionClassesAndSettings(t *testing.T) {
	g := ReadGuards("conduit/user/views.py", []byte(`from flask_jwt_extended import jwt_required

@blueprint.route('/api/user', methods=('PUT',))
@jwt_required
@use_kwargs(user_schema)
def update_user(**kwargs):
    pass


class UserView(RetrieveUpdateAPIView):
    permission_classes = (IsAuthenticated,)

    def retrieve(self, request):
        pass

@blueprint.before_request
def load_user():
    pass
`))
	wantDecls(t, g,
		"route .update_user jwt_required",
		"route .update_user use_kwargs",
		"controller UserView IsAuthenticated pattern=attr:permission_classes",
		"group  load_user var=blueprint",
	)
	s := ReadDjangoSettings(`MIDDLEWARE = [
    'django.middleware.security.SecurityMiddleware',
]

REST_FRAMEWORK = {
    'DEFAULT_AUTHENTICATION_CLASSES': (
        'conduit.apps.authentication.backends.JWTAuthentication',
    ),
    'PAGE_SIZE': 20,
}
`)
	if len(s.Middleware) != 1 || s.Middleware[0].Name != "SecurityMiddleware" {
		t.Fatalf("middleware = %+v", s.Middleware)
	}
	if a := s.Defaults["authentication_classes"]; len(a) != 1 || a[0].Qual != "conduit.apps.authentication.backends.JWTAuthentication" || a[0].Line != 7 {
		t.Fatalf("defaults = %+v", s.Defaults)
	}
}

func TestPhoenixPipelinesAndControllerPlugs(t *testing.T) {
	r := ReadGuards("lib/app_web/router.ex", []byte(`defmodule AppWeb.Router do
  pipeline :api do
    plug(:accepts, ["json"])
    plug(
      Guardian.Plug.Pipeline,
      module: AppWeb.Guardian
    )
  end

  pipeline :browser do
    plug(:fetch_session)
  end

  scope "/", AppWeb do
    pipe_through(:api)
    post("/profiles/:username/follow", ProfileController, :follow)
  end
end
`))
	wantDecls(t, r,
		"group  accepts lines=15-17",
		"group  Pipeline lines=15-17",
	)
	c := ReadGuards("lib/app_web/controllers/profile_controller.ex", []byte(`defmodule AppWeb.ProfileController do
  use AppWeb, :controller
  plug(Guardian.Plug.EnsureAuthenticated when action in [:follow, :unfollow])
  plug :load when action not in [:index]

  def follow(conn, params), do: conn
end
`))
	wantDecls(t, c,
		"controller ProfileController EnsureAuthenticated only=follow,unfollow",
		"controller ProfileController load except=index",
	)
}

func TestRustWrapLayersAndExtractors(t *testing.T) {
	g := ReadGuards("src/main.rs", []byte(`HttpServer::new(move || {
    App::new()
        .wrap(Logger::default())
        .wrap(app::drivers::middlewares::auth::Authentication)
        .configure(routes)
})

impl FromRequest for AuthUser {
    type Rejection = Error;
    async fn from_request(req: &mut RequestParts<Body>) -> Result<Self, Self::Rejection> {}
}
`))
	wantDecls(t, g,
		"global  Logger var=actix",
		"global  Authentication var=actix",
		"route AuthUser from_request pattern=extractor:AuthUser var=FromRequest",
	)
}

// realworld-axum-sqlx: the router comes from a function (`api_router()`),
// not a `Router::new()` in this file, and its global layers are written in
// a multi-line `ServiceBuilder::new().layer(...).layer(...)` chain. Each layer
// is a global guard; the ServiceBuilder that groups them is not one, and a
// `.layer(` in a file that uses no axum is not read.
func TestRustAxumServiceBuilderLayers(t *testing.T) {
	g := ReadGuards("src/http/mod.rs", []byte(`use axum::{AddExtensionLayer, Router};
use tower::ServiceBuilder;

pub async fn serve(config: Config, db: PgPool) -> anyhow::Result<()> {
    let app = api_router().layer(
        ServiceBuilder::new()
            .layer(AddExtensionLayer::new(ApiContext {
                config: Arc::new(config),
                db,
            }))
            // Enables logging. Use RUST_LOG=tower_http=debug
            .layer(TraceLayer::new_for_http()),
    );
    let other = Router::new().layer(ServiceBuilder::new().layer(CorsLayer::permissive()).layer(CompressionLayer::new()));
}
`))
	wantDecls(t, g,
		"global  AddExtensionLayer var=axum",
		"global  TraceLayer var=axum",
		"global  CorsLayer var=axum",
		"global  CompressionLayer var=axum",
	)
	none := ReadGuards("src/client.rs", []byte(`fn client() {
    let svc = ServiceBuilder::new()
        .layer(TimeoutLayer::new(d))
        .service(c);
}
`))
	wantDecls(t, none)
}

func TestKtorAuthenticateBlocksAndInstalls(t *testing.T) {
	g := ReadGuards("Routing.kt", []byte(`fun Application.configureRouting() {
    install(StatusPages) {
        exception<Throwable> { call, cause -> }
    }
    routing {
        authenticate("auth-jwt") {
            get("/me") { call.respond("me") }
        }
        get("/open") { call.respond("open") }
    }
}
`))
	wantDecls(t, g,
		"global  StatusPages",
		"group  authenticate lines=6-8",
	)
}

func TestNextMiddlewareMatcher(t *testing.T) {
	name, _, line, matchers := NextMiddleware(`import { withAuth } from "next-auth/middleware"

export default withAuth(
  async function middleware(req) {
    return null
  },
)

export const config = {
  matcher: ["/dashboard/:path*", "/login"],
}
`)
	if name != "middleware" || line != 3 || !slices.Equal(matchers, []string{"/dashboard/:path*", "/login"}) {
		t.Fatalf("got %q line %d %v", name, line, matchers)
	}
	for route, want := range map[string]bool{"/dashboard": true, "/dashboard/billing": true, "/login": true, "/api/users": false, "/dashboards": false} {
		got := false
		for _, m := range matchers {
			got = got || NextMatch(m, route)
		}
		if got != want {
			t.Errorf("%s matched = %v, want %v", route, got, want)
		}
	}
}

func TestRoutePatternsFoldParameters(t *testing.T) {
	cases := []struct {
		pattern, route string
		want           bool
	}{
		{"/p/:topic", "/p/:topic", true},
		{"/p/:topic", "/p/{topic}", true},
		{"/p/:topic", "/p/:topic/:article", false},
		{"articles/*", "/articles/feed", true},
	}
	for _, c := range cases {
		if got := RoutePathMatches(c.pattern, c.route); got != c.want {
			t.Errorf("RoutePathMatches(%q, %q) = %v", c.pattern, c.route, got)
		}
	}
	if !RouteSuffixMatches("articles/feed", "/api/articles/feed") || RouteSuffixMatches("articles/feed", "/api/myarticles/feed") {
		t.Error("RouteSuffixMatches is not segment-aligned")
	}
}

func TestGoGuardsReadUsesGroupsInitsAndInterceptors(t *testing.T) {
	g := GoGuards([]byte(`package main

func main() {
	r := router.New()
	v1 := r.Group("/api")
	v1.Use(users.AuthMiddleware(false))
	user := v1.Group("/user", jwtMiddleware)
	user.PUT("", h.UpdateUser)
	r.Route("/articles", func(r chi.Router) {
		r.Use(ArticleCtx)
		r.Get("/", list)
	})
	s := grpc.NewServer(grpc.Creds(c), grpc.UnaryInterceptor(unaryInterceptor), grpc.StreamInterceptor(streamInterceptor))
	pb.RegisterEchoServer(s, &server{})
}
`))
	var uses []string
	for _, u := range g.Uses["main"] {
		uses = append(uses, u.Var.Root+u.Var.Prefix+" "+strings.Join(u.Args, ","))
	}
	want := []string{"r/api users.AuthMiddleware(false)", "r/api/user jwtMiddleware", "r/articles ArticleCtx"}
	if !slices.Equal(uses, want) {
		t.Fatalf("uses = %v, want %v", uses, want)
	}
	if in := g.Inits["main"]; len(in) == 0 || in[0].Var != "r" || in[0].Qual != "router" || in[0].Func != "New" {
		t.Fatalf("inits = %+v", g.Inits["main"])
	}
	if len(g.GRPC) != 1 || g.GRPC[0].Services[0] != "Echo" || len(g.GRPC[0].Interceptors) != 2 ||
		g.GRPC[0].Interceptors[0].Name != "unaryInterceptor" || g.GRPC[0].Interceptors[1].Stream != true {
		t.Fatalf("grpc = %+v", g.GRPC)
	}
}
