package api

import (
	"strings"
	"testing"
)

// TestRouteStylesNotRoutes holds, for each registration style read, code that
// looks like it and registers nothing, or not that.
func TestRouteStylesNotRoutes(t *testing.T) {
	for _, tt := range []struct {
		name, file, src string
		want            string // "METHOD path" of every route, "; " apart
	}{
		{"js: route() of another kind of object", "a.js", `
const map = new Map();
map.route('/x').get(key);
const r = fetcher.route('/y').get(h);
`, ""},
		{"js: chained verbs keep a path only for handlers", "a.js", `
const express = require('express');
const app = express();
app.get('/a', h);
cache.get('k').set(h);
`, "GET /a"},
		{"js: less-than is no type argument", "a.ts", `
import express from 'express';
const app = express();
if (a < b) { x(); } else if (c > (d)) { y(); }
app.get('/a', h);
`, "GET /a"},
		{"koa: register with no list of methods", "a.js", `
const Router = require('koa-router');
const router = new Router();
registry.register('/x', opts, h);
router.get('/a', h);
`, "GET /a"},
		{"hono: openapi() outside hono", "a.ts", `
client.openapi(spec, handler);
`, ""},
		{"rust: route attribute of another crate", "a.rs", `
use rocket::get;
#[other::route(GET, uri = "/a")]
fn a() {}
#[route(HEAD, uri = "/b")]
fn b() {}
`, ""},
		{"rust: any() that is no method router", "a.rs", `
use axum::{routing::get, Router};
fn main() {
    let app = Router::new().route("/a", get(h).layer(any(x)));
    let found = list.iter().any(p);
}
`, "GET /a"},
		{"rust: to() outside a resource", "a.rs", `
use actix_web::{web, App};
fn main() {
    let x = path.to(dest);
    let r = App::new().service(web::resource("/a").route(web::get().to(h)));
}
`, "GET /a"},
		{"go: a call chained on something that is no router", "main.go", `package main

import "github.com/gin-gonic/gin"

func main() {
	r := gin.New()
	r.Routes().GET("/x", h)
	r.GET("/a", h)
}
`, "GET /a"},
		{"go: a table changed after it is written", "main.go", `package main

import "net/http"

func main() {
	mux := http.NewServeMux()
	routes := map[string]http.HandlerFunc{"/a": a}
	routes["/b"] = b
	for p, h := range routes {
		mux.HandleFunc(p, h)
	}
}
`, "ANY /…"},
		{"go: a gateway pattern that does not run", "a.pb.gw.go", `package pb

func f() {
	mux.Handle("GET", pattern_A_0, func() {})
}

var pattern_A_0 = runtime.MustPattern(runtime.NewPattern(1, []int{2, 9}, []string{"v1"}, ""))
`, ""},
		{"laravel: a view inside a handler", "routes/web.php", `<?php
Route::get('/a', function () { return View::make('x'); });
Session::view('/b', 'x');
`, "GET /a"},
		{"laravel: a variable assigned twice", "routes/web.php", `<?php
$p = 'one';
$p = 'two';
Route::get("$p/a", [C::class, 'a']);
`, "GET /…/a"},
		{"python: a rule added with no path in sight", "a.py", `
from flask import Flask
def register(app, rule, f):
    app.add_url_rule(rule, view_func=f)
`, ""},
		{"django: path() of another library", "a/urls.py", `
from pathlib import Path
urlpatterns = [path("a/", views.a)]
p = path(base, name)
q = os.path("x", "y")
`, "ANY /a/"},
		{"django: a list nothing serves", "a/urls.py", `
urlpatterns = [path("a/", views.a)]
`, "ANY /a/"},
		{"spring: capitals in a file without router functions", "A.java", `
import a.b.Http;
class A {
    void f() { Http.GET("/a", h); route(GET("/b"), h); }
}
`, ""},
		{"spring: predicate that is no route", "A.java", `
import static org.springframework.web.reactive.function.server.RequestPredicates.*;
class A {
    boolean f() { return test(GET("/b")); }
}
`, ""},
		{"spring: a local String of an interface's default method", "A.java", `
import org.springframework.web.bind.annotation.*;
interface A {
    default void f() { String BASE = "/no"; }
    @GetMapping(BASE)
    String a();
}
`, "GET /…"},
		{"ktor: handle and webSocket outside routing", "A.kt", `
import io.ktor.client.*
fun f() {
    handle { x() }
    client.webSocket("/live") { }
    get<Articles> { }
}
`, ""},
		{"vapor: get on something that is no builder", "a.swift", `
import Vapor
func f(req: Request) {
    cache.get("key") { x in }
    client.webSocket("live") { a in }
    req.headers.on(.GET, "x")
}
`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, r := range Extract(tt.file, []byte(tt.src)) {
				got = append(got, r.Signature())
				if strings.Contains(r.Path, UnreadPart) && r.Unresolved == "" {
					t.Errorf("%s is not marked", r.Signature())
				}
			}
			if g := strings.Join(got, "; "); g != tt.want {
				t.Errorf("got  %s\nwant %s", g, tt.want)
			}
		})
	}
}

// TestFillConstsLeavesOwnNames: a name the file binds itself is not another
// file's constant, and a call, a key or an import is not a use of one.
func TestFillConstsLeavesOwnNames(t *testing.T) {
	value := func(n string) (string, bool) { return "/v", n == "USERS" || n == "paths.USERS" }
	for _, tt := range []struct{ file, src, want string }{
		{"a.go", "r.Get(paths.USERS, h)", `r.Get("/v", h)`},
		{"a.go", "USERS := x()\nr.Get(USERS, h)", "USERS := x()\nr.Get(USERS, h)"},
		{"a.go", "func f(USERS string) { r.Get(USERS, h) }", "func f(USERS string) { r.Get(USERS, h) }"},
		{"a.js", "app.get(USERS(), h)", "app.get(USERS(), h)"},
		{"a.js", "x = { USERS: 1 }", "x = { USERS: 1 }"},
		{"a.js", "app.get(`${USERS}/a`, h)", "app.get(`/v/a`, h)"},
		{"a.py", "from paths import USERS\n@app.get(USERS)", "from paths import USERS\n@app.get(\"/v\")"},
		{"a.py", "# USERS\nx = \"USERS\"", "# USERS\nx = \"USERS\""},
	} {
		if got := FillConsts(tt.file, tt.src, value); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.src, got, tt.want)
		}
	}
}

// TestPythonSettingsDefaultIsNoConstant: the environment replaces it.
func TestPythonSettingsDefaultIsNoConstant(t *testing.T) {
	f := ReadFileConsts("a.py", "class Settings(BaseSettings):\n    API: str = \"/x\"\nclass Paths:\n    USERS = \"/users\"\n")
	if f.Declares("Settings.API") {
		t.Error("a settings class's default was read as a constant")
	}
	if v, _ := f.Value("Paths.USERS", func(string) (string, bool) { return "", false }); v != "/users" {
		t.Errorf("Paths.USERS = %q", v)
	}
}
