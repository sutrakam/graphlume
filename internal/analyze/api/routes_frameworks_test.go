package api

import (
	"sort"
	"testing"
)

func routeSet(routes []Route) []string {
	var out []string
	for _, r := range routes {
		m := r.Method
		if m == "" {
			m = "ANY"
		}
		out = append(out, m+" "+r.Path)
	}
	sort.Strings(out)
	return out
}

func wantRoutes(t *testing.T, routes []Route, want ...string) {
	t.Helper()
	got := routeSet(routes)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("got %d routes %v, want %d %v", len(got), got, len(want), want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("routes differ:\n got  %v\n want %v", got, want)
		}
	}
}

func TestRailsRoutes(t *testing.T) {
	src := `Rails.application.routes.draw do
  root to: 'home#index'
  get '/health', to: 'health#show'
  post 'login' => 'sessions#create'

  resources :users, only: [:index, :show] do
    member do
      get :preview
    end
    collection do
      get :search
    end
    resources :posts, except: [:edit, :new]
  end

  namespace :admin do
    resources :orders, only: %i[index destroy]
    resource :dashboard, only: :show
  end

  scope '/api' do
    get 'ping', to: 'api#ping'
  end

  concern :commentable do
    get :hidden
  end
end
`
	r := Extract("config/routes.rb", []byte(src))
	wantRoutes(t, r,
		"GET /", "GET /health", "POST /login",
		"GET /users", "GET /users/:id", "GET /users/:id/preview", "GET /users/search",
		"GET /users/:user_id/posts", "POST /users/:user_id/posts", "GET /users/:user_id/posts/:id",
		"PATCH /users/:user_id/posts/:id", "PUT /users/:user_id/posts/:id", "DELETE /users/:user_id/posts/:id",
		"GET /admin/orders", "DELETE /admin/orders/:id", "GET /admin/dashboard",
		"GET /api/ping",
	)
	for _, rt := range r {
		if rt.Signature() == "GET /admin/orders" && (rt.Handler != "index" || rt.HandlerRecv != "Admin::OrdersController") {
			t.Errorf("admin index handler = %s#%s", rt.HandlerRecv, rt.Handler)
		}
		if rt.Signature() == "GET /health" && (rt.Handler != "show" || rt.HandlerRecv != "HealthController") {
			t.Errorf("health handler = %s#%s", rt.HandlerRecv, rt.Handler)
		}
	}
	if got := Extract("app/models/user.rb", []byte(src)); len(got) != 0 {
		t.Errorf("a non-routes Ruby file produced routes: %v", signatures(got))
	}
}

func TestLaravelRoutes(t *testing.T) {
	src := `<?php

use Illuminate\Support\Facades\Route;

Route::get('/ping', fn () => 'pong');
Route::get('/users', [UserController::class, 'index']);
Route::post('/users', 'UserController@store')->name('users.store');
Route::match(['get', 'post'], '/form', [FormController::class, 'handle']);

Route::prefix('admin')
    ->middleware('auth')
    ->group(function () {
        Route::get('/stats/{period}', [StatsController::class, 'show']);
        Route::resource('photos', PhotoController::class)->only(['index', 'show']);
    });

Route::group(['prefix' => 'v1'], function () {
    Route::apiResource('items', ItemController::class);
    Route::controller(OrderController::class)->group(function () {
        Route::delete('/orders/{order}', 'destroy');
    });
});
`
	r := Extract("routes/web.php", []byte(src))
	wantRoutes(t, r,
		"GET /ping", "GET /users", "POST /users", "GET /form", "POST /form",
		"GET /admin/stats/{period}", "GET /admin/photos", "GET /admin/photos/{photo}",
		"GET /v1/items", "POST /v1/items", "GET /v1/items/{item}",
		"PUT /v1/items/{item}", "PATCH /v1/items/{item}", "DELETE /v1/items/{item}",
		"DELETE /v1/orders/{order}",
	)
	for _, rt := range r {
		switch rt.Signature() {
		case "GET /users":
			if rt.Handler != "index" || rt.HandlerRecv != "UserController" {
				t.Errorf("GET /users handler = %s#%s", rt.HandlerRecv, rt.Handler)
			}
		case "POST /users":
			if rt.Handler != "store" || rt.HandlerRecv != "UserController" {
				t.Errorf("POST /users handler = %s#%s", rt.HandlerRecv, rt.Handler)
			}
		case "DELETE /v1/orders/{order}":
			if rt.Handler != "destroy" || rt.HandlerRecv != "OrderController" {
				t.Errorf("delete handler = %s#%s", rt.HandlerRecv, rt.Handler)
			}
		}
	}
	if got := Extract("app/Services/Billing.php", []byte("<?php\nRoute::get('/x', 'A@b');\n")); len(got) != 0 {
		t.Errorf("Route:: outside routes/ produced routes: %v", signatures(got))
	}
}

func TestSymfonyAttributeRoutes(t *testing.T) {
	src := `<?php

namespace App\Controller;

#[Route('/api/products', name: 'product_')]
class ProductController extends AbstractController
{
    #[Route('', name: 'list', methods: ['GET'])]
    public function list(): Response {}

    #[Route(
        '/{id}',
        name: 'show',
        methods: ['GET', 'HEAD'],
    )]
    public function show(int $id): Response {}

    #[Route(path: '/{id}', methods: ['DELETE'])]
    public function remove(int $id): Response {}

    #[Route('/any')]
    public function any(): Response {}
}
`
	r := Extract("src/Controller/ProductController.php", []byte(src))
	wantRoutes(t, r,
		"GET /api/products", "GET /api/products/{id}", "DELETE /api/products/{id}",
		"ANY /api/products/any",
	)
	for _, rt := range r {
		if rt.Signature() == "DELETE /api/products/{id}" && (rt.Handler != "remove" || rt.HandlerRecv != "ProductController") {
			t.Errorf("remove handler = %s#%s", rt.HandlerRecv, rt.Handler)
		}
	}
}

func TestPhoenixRoutes(t *testing.T) {
	src := `defmodule MyAppWeb.Router do
  use MyAppWeb, :router

  pipeline :browser do
    plug :accepts, ["html"]
  end

  pipeline :api do
    plug :accepts, ["json"]
  end

  scope "/", MyAppWeb do
    pipe_through :browser

    get "/", PageController, :home
    resources "/posts", PostController, only: [:index, :show]
  end

  scope "/api", MyAppWeb.Api, as: :api do
    pipe_through :api

    post "/login", SessionController, :create
    scope "/v2" do
      delete "/sessions/:id", SessionController, :delete
    end
    forward "/admin", AdminPlug
  end
end
`
	r := Extract("lib/my_app_web/router.ex", []byte(src))
	wantRoutes(t, r,
		"GET /", "GET /posts", "GET /posts/:id",
		"POST /api/login", "DELETE /api/v2/sessions/:id",
	)
	for _, rt := range r {
		if rt.Signature() == "POST /api/login" && (rt.Handler != "create" || rt.HandlerRecv != "MyAppWeb.Api.SessionController") {
			t.Errorf("login handler = %s#%s", rt.HandlerRecv, rt.Handler)
		}
		if rt.Signature() == "GET /" && rt.HandlerRecv != "MyAppWeb.PageController" {
			t.Errorf("home recv = %s", rt.HandlerRecv)
		}
	}
	if got := Extract("lib/my_app_web/other.ex", []byte(src)); len(got) != 0 {
		t.Errorf("non-router file produced routes: %v", signatures(got))
	}
}

func TestASPNetMVCRoutes(t *testing.T) {
	src := `using Microsoft.AspNetCore.Mvc;

namespace Shop.Api.Controllers
{
    [ApiController]
    [Route("api/[controller]")]
    public class OrdersController : ControllerBase
    {
        [HttpGet]
        public IActionResult List() => Ok();

        [HttpGet("{id}")]
        public async Task<IActionResult> Get(int id) => Ok();

        [HttpPost, Authorize]
        public IActionResult Create([FromBody] Order o) => Ok();

        [HttpDelete("{id:int}")]
        public IActionResult Remove(int id) => Ok();

        [HttpGet("/health")]
        public IActionResult Health() => Ok();

        [HttpPut("[action]/{id}")]
        public IActionResult Archive(int id) => Ok();
    }

    public class OrderHelper
    {
        [HttpGet("nope")]
        public void Helper() {}
    }
}
`
	r := Extract("Controllers/OrdersController.cs", []byte(src))
	wantRoutes(t, r,
		"GET /api/Orders", "GET /api/Orders/{id}", "POST /api/Orders",
		"DELETE /api/Orders/{id:int}", "GET /health", "PUT /api/Orders/Archive/{id}",
	)
	for _, rt := range r {
		if rt.Signature() == "GET /api/Orders/{id}" && (rt.Handler != "Get" || rt.HandlerRecv != "OrdersController") {
			t.Errorf("handler = %s#%s", rt.HandlerRecv, rt.Handler)
		}
	}
}

// CommonJS and module-format TypeScript files carry Express routes like any
// other JavaScript file.
func TestExpressRoutesInCJS(t *testing.T) {
	src := `const express = require('express');
const app = express();
app.get('/health', (req, res) => res.send('ok'));
app.post('/items', createItem);
`
	for _, path := range []string{"server.cjs", "server.mjs", "server.mts", "server.cts"} {
		t.Run(path, func(t *testing.T) {
			routes := Extract(path, []byte(src))
			wantRoutes(t, routes, "GET /health", "POST /items")
		})
	}
}
