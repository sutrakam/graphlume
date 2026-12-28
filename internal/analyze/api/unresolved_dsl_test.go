package api

import "testing"

// Router DSLs nest their prefixes in blocks: one that is computed leaves its
// routes with an unread part, never at the path written beside them.
func TestDSLPrefixesThatAreNotLiterals(t *testing.T) {
	runRouteCases(t, []routeCase{
		{"rails", "config/routes.rb", `Rails.application.routes.draw do
  scope API_PATH do
    get "/a", to: "x#a"
  end
  scope path: Settings.base do
    get "/b", to: "x#b"
  end
  scope path: nil, module: "m" do
    get "/n", to: "x#n"
  end
  namespace :v1 do
    resources :cats, path: CATS, only: [:index]
    get "/c", to: "x#c"
  end
  namespace :v2, path: V2 do
    get "/d", to: "x#d"
  end
end
`, []string{"GET /…/a ?", "GET /…/b ?", "GET /n", "GET /v1/… ?", "GET /v1/c", "GET /…/d ?"}},
		{"phoenix", "lib/w/router.ex", `defmodule W.Router do
  use Phoenix.Router
  @base "/api"
  scope @base, W do
    get "/a", A, :a
  end
  scope @other, W do
    get "/b", A, :b
  end
  scope path: "/kw", alias: W do
    get "/c", A, :c
  end
  scope "/v/#{x}", W do
    get "/d", A, :d
  end
  scope "/v", W do
    get "/e", A, :e
  end
  scope alias: W do
    get "/f", A, :f
  end
end
`, []string{"GET /api/a", "GET /…/b ?", "GET /kw/c", "GET /v/…/d ?", "GET /v/e", "GET /f"}},
		{"sinatra", "app.rb", `require 'sinatra'
require 'sinatra/namespace'
namespace BASE do
  get '/a' do
  end
end
namespace '/v' do
  get '/b' do
  end
end
`, []string{"GET /…/a ?", "GET /v/b"}},
		{"grape", "api.rb", `class A < Grape::API
  prefix Settings.api
  resource :users do
    get ':id' do
    end
  end
  namespace BASE do
    get do
    end
    get PATHC do
    end
  end
end
class B < Grape::API
  prefix :api
  get 'x' do
  end
end
`, []string{"GET /…/users/:id ?", "GET /…/… ?", "GET /…/…/… ?", "GET /api/x"}},
		{"hapi", "s.js", `const Hapi = require('@hapi/hapi');
const BASE = '/base';
const server = Hapi.server();
const plug = { name: 'p', register: async function (srv) {
  srv.route({ method: 'GET', path: '/in', handler: h });
} };
server.route({ method: 'GET', path: BASE + '/a', handler: h });
server.route({ method: 'GET', path: '/a' + X, handler: h });
server.route({ method: 'GET', path: '/b', handler: h });
server.register(plug, { routes: { prefix: '/v1' } });
`, []string{"GET /base/a", "GET /a… ?", "GET /b", "GET /v1/in"}},
		{"hapi plugin on one line", "p.js", `const Boom = require('@hapi/boom');
exports.plugin = { name: 'p', register: async function (server) { server.route([{ method: 'GET', path: '/c', handler: h }, { method: ['PUT', 'POST'], path: '/d', handler: h }]); } };
`, []string{"GET /c", "PUT /d", "POST /d"}},
		{"spring placeholder", "A.java", `import org.springframework.web.bind.annotation.*;
@RestController
@RequestMapping("${api.base}/a")
public class A {
  @GetMapping("/x")
  public String x() { return ""; }
}
`, []string{"GET /…/a/x ?"}},
		// A name that holds a path is a route's only on a router.
		{"express look-alikes", "a.js", `const express = require('express');
const app = express();
const KEY = '/not/a/route';
config.get(KEY, fallback);
cache.delete(KEY, done);
module.exports = (router) => { router.get(KEY, show); };
app.get(KEY, show);
`, []string{"GET /not/a/route", "GET /not/a/route"}},
	})
}
