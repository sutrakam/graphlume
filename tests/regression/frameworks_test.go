package regression

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/analyze/api"
)

// frameworkFixture is the smallest source file in which a framework declares a
// route, at the path that framework's convention needs.
type frameworkFixture struct {
	path string
	src  string
}

// frameworkFixtures holds one generated fixture per framework the docs claim
// route discovery for. Adding a framework to the docs or to
// api.SupportedFrameworks without adding its fixture here fails
// TestEveryClaimedFrameworkHasFixture.
var frameworkFixtures = map[api.Framework]frameworkFixture{
	api.FrameworkSpring:        {"src/main/java/p/Ctl.java", "@RestController\n@RequestMapping(\"/payment\")\npublic class Ctl {\n    @PostMapping(\"/callback\")\n    public void handle() {}\n}\n"},
	api.FrameworkGoHTTP:        {"main.go", "package main\n\nfunc main() {\n\tmux := http.NewServeMux()\n\tmux.HandleFunc(\"/health\", healthHandler)\n}\n"},
	api.FrameworkGoChi:         {"router.go", "package main\n\nfunc routes() {\n\tr.Get(\"/users/{id}\", getUser)\n}\n"},
	api.FrameworkFastAPI:       {"app/main.py", "from fastapi import FastAPI\n\napp = FastAPI()\n\n@app.get(\"/items/{item_id}\")\nasync def read_item(item_id: int):\n    return {}\n"},
	api.FrameworkFlask:         {"app/flask_app.py", "from flask import Flask\n\napp = Flask(__name__)\n\n@app.route(\"/legacy\", methods=[\"POST\"])\ndef legacy():\n    return \"\"\n"},
	api.FrameworkDjango:        {"shop/urls.py", "from django.urls import path\nfrom . import views\n\nurlpatterns = [\n    path(\"users/<int:id>/\", views.user_detail),\n]\n"},
	api.FrameworkExpress:       {"server.js", "const app = express();\n\napp.get('/users', listUsers);\n"},
	api.FrameworkNest:          {"users.controller.ts", "import { Controller, Get } from '@nestjs/common';\n\n@Controller('users')\nexport class UsersController {\n  @Get(':id')\n  findOne() {}\n}\n"},
	api.FrameworkNext:          {"app/api/orders/route.ts", "export async function GET() { return Response.json([]); }\n"},
	api.FrameworkSvelteKit:     {"src/routes/api/items/+server.ts", "export const GET = () => new Response('[]');\n"},
	api.FrameworkNuxt:          {"server/api/users/[id].get.ts", "export default defineEventHandler(() => ({}))\n"},
	api.FrameworkRemix:         {"app/routes/users.$id.tsx", "export async function loader() { return null }\n"},
	api.FrameworkTRPC:          {"server/router.ts", "import { initTRPC } from '@trpc/server';\nconst t = initTRPC.create();\nexport const r = t.router({\n  ping: t.procedure.query(() => 'ok'),\n});\n"},
	api.FrameworkCSharpMinimal: {"Program.cs", "var app = builder.Build();\napp.MapGet(\"/health\", HealthCheck);\n"},
	api.FrameworkRustActix:     {"src/handlers.rs", "use actix_web::{get, Responder};\n\n#[get(\"/api/v1/items\")]\nasync fn list_items() -> impl Responder {\n    \"items\"\n}\n"},
	api.FrameworkRustRocket:    {"src/main.rs", "use rocket::get;\n\n#[get(\"/hello/<name>\")]\nfn hello(name: &str) -> String {\n    name.to_string()\n}\n"},
	api.FrameworkRustAxum:      {"src/main.rs", "use axum::{routing::get, Router};\n\nfn app() -> Router {\n    Router::new().route(\"/health\", get(health_check))\n}\n"},
	api.FrameworkJAXRS:         {"src/main/java/p/Res.java", "import jakarta.ws.rs.GET;\nimport jakarta.ws.rs.Path;\n\n@Path(\"/orders\")\npublic class Res {\n    @GET\n    public String list() { return \"\"; }\n}\n"},
	api.FrameworkMicronaut:     {"src/main/java/p/Ctl.java", "import io.micronaut.http.annotation.Controller;\nimport io.micronaut.http.annotation.Get;\n\n@Controller(\"/books\")\npublic class Ctl {\n    @Get(\"/{id}\")\n    public String show() { return \"\"; }\n}\n"},
	api.FrameworkKtor:          {"src/main/kotlin/App.kt", "import io.ktor.server.routing.*\n\nfun Application.module() {\n    routing {\n        get(\"/health\") { }\n    }\n}\n"},
	api.FrameworkFastify:       {"server.js", "const fastify = require('fastify')()\n\nfastify.route({\n  method: 'GET',\n  url: '/ping',\n  handler: ping,\n})\n"},
	api.FrameworkGRPC:          {"proto/users.proto", "syntax = \"proto3\";\n\nservice UserService {\n  rpc GetUser(GetUserRequest) returns (User);\n}\n"},
	api.FrameworkGraphQL:       {"src/resolvers.js", "const resolvers = {\n  Query: {\n    orders: (parent, args, ctx) => ctx.db.orders(),\n  },\n};\n"},
	api.FrameworkWebSocket:     {"app/ws.py", "@router.websocket(\"/ws/tasks/{task_id}\")\nasync def task_updates(websocket: WebSocket, task_id: int):\n    await websocket.accept()\n"},
	api.FrameworkMCP:           {"server/tools.py", "mcp = FastMCP(\"ops\")\n\n@mcp.tool()\ndef restart_service(name: str) -> str:\n    return do_restart(name)\n"},
	api.FrameworkASPNetMVC:     {"Controllers/OrdersController.cs", "using Microsoft.AspNetCore.Mvc;\n\n[ApiController]\n[Route(\"api/[controller]\")]\npublic class OrdersController : ControllerBase\n{\n    [HttpGet(\"{id}\")]\n    public IActionResult Get(int id) => Ok();\n}\n"},
	api.FrameworkRails:         {"config/routes.rb", "Rails.application.routes.draw do\n  get '/health', to: 'health#show'\nend\n"},
	api.FrameworkLaravel:       {"routes/web.php", "<?php\n\nuse Illuminate\\Support\\Facades\\Route;\n\nRoute::get('/users', [UserController::class, 'index']);\n"},
	api.FrameworkSymfony:       {"src/Controller/ProductController.php", "<?php\n\nnamespace App\\Controller;\n\nclass ProductController extends AbstractController\n{\n    #[Route('/products', name: 'list', methods: ['GET'])]\n    public function list(): Response {}\n}\n"},
	api.FrameworkPhoenix:       {"lib/my_app_web/router.ex", "defmodule MyAppWeb.Router do\n  use MyAppWeb, :router\n\n  scope \"/api\", MyAppWeb do\n    post \"/login\", SessionController, :create\n  end\nend\n"},
	api.FrameworkNodeHTTP:      {"server.js", "import http from 'node:http';\nhttp.createServer((req, res) => {\n  if (req.method === 'GET' && req.url === '/health') { res.end('ok'); }\n});\n"},
	api.FrameworkHono:          {"app.ts", "import { Hono } from 'hono';\nconst app = new Hono();\napp.get('/ping', (c) => c.text('pong'));\n"},
	api.FrameworkExpo:          {"app/users/[id]+api.ts", "export async function GET(request: Request) { return Response.json({}); }\n"},
	api.FrameworkSinatra:       {"app.rb", "require 'sinatra'\n\nget '/health' do\n  'ok'\nend\n"},
	api.FrameworkPlay:          {"conf/routes", "GET     /health     controllers.Health.check()\n"},
	api.FrameworkKoa:           {"src/router.js", "const Router = require('@koa/router');\nconst router = new Router();\nrouter.get('/health', health);\nmodule.exports = router;\n"},
	api.FrameworkVapor:         {"Sources/App/routes.swift", "import Vapor\n\nfunc routes(_ app: Application) throws {\n    app.get(\"health\") { req in \"ok\" }\n}\n"},
	api.FrameworkHapi:          {"server.js", "const Hapi = require('@hapi/hapi');\nconst server = Hapi.server({ port: 3000 });\nserver.route({ method: 'GET', path: '/health', handler: health });\n"},
	api.FrameworkGrape:         {"app/api/health.rb", "class Health < Grape::API\n  get :health do\n    'ok'\n  end\nend\n"},
}

var discoveryClaim = regexp.MustCompile(`Discovery covers ([a-z0-9, -]+)\.`)

// claimedFrameworks returns every framework the docs say discovery covers,
// plus the ones the code itself lists.
func claimedFrameworks(t *testing.T) []api.Framework {
	t.Helper()
	set := map[api.Framework]bool{}
	for _, f := range api.SupportedFrameworks() {
		set[f] = true
	}
	docs := filepath.Join("..", "..", "docs")
	err := filepath.Walk(docs, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range discoveryClaim.FindAllStringSubmatch(string(body), -1) {
			for _, name := range strings.Split(m[1], ",") {
				if name = strings.TrimSpace(name); name != "" {
					set[api.Framework(name)] = true
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var out []api.Framework
	for f := range set {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// TestEveryClaimedFrameworkHasFixture fails for a framework the docs or
// SupportedFrameworks claim that has no fixture, and for a fixture that no
// longer produces a route of its framework.
func TestEveryClaimedFrameworkHasFixture(t *testing.T) {
	claimed := claimedFrameworks(t)
	if len(claimed) < 16 {
		t.Fatalf("found %d claimed frameworks; the docs claim at least 16", len(claimed))
	}
	for _, fw := range claimed {
		t.Run(string(fw), func(t *testing.T) {
			fx, ok := frameworkFixtures[fw]
			if !ok {
				t.Fatalf("%s is claimed in docs/ or SupportedFrameworks with no fixture in frameworkFixtures", fw)
			}
			root := t.TempDir()
			writeFile(t, root, fx.path, fx.src)
			body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(fx.path)))
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range api.Extract(fx.path, body) {
				if r.Framework == fw {
					return
				}
			}
			t.Errorf("fixture %s yields no %s route", fx.path, fw)
		})
	}
}
