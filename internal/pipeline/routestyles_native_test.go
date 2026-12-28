package pipeline

var rocketStyles = []routeStyle{
	{name: "attributes", src: `== src/main.rs
#[macro_use] extern crate rocket;
#[get("/a")]
fn a() -> String { String::new() }
#[post("/b", format = "json", data = "<d>")]
fn b(d: String) {}
#[put("/c/<id>", rank = 2)]
fn c(id: u8) {}
#[delete("/d/<rest..>")]
fn d(rest: PathBuf) {}
#[launch]
fn rocket() -> _ {
    rocket::build().mount("/", routes![a, b, c, d])
}
`, want: "GET /a; POST /b; PUT /c/<id>; DELETE /d/<rest..>"},
	{name: "query parameters", src: `== src/main.rs
#[rocket::get("/s?<q>&<page>")]
fn s(q: &str, page: usize) {}
#[rocket::launch]
fn rocket() -> _ {
    rocket::build().mount("/", rocket::routes![s])
}
`, want: "GET /s?<q>&<page>"},
	{name: "route attribute", src: `== src/main.rs
#[macro_use] extern crate rocket;
#[route(GET, uri = "/a")]
fn a() {}
#[route("/b", method = PUT)]
fn b() {}
#[launch]
fn rocket() -> _ {
    rocket::build().mount("/r", routes![a, b])
}
`, want: "GET /r/a; PUT /r/b"},
	{name: "constant mount", src: `== src/main.rs
#[macro_use] extern crate rocket;
const BASE: &str = "/api";
#[get("/a")]
fn a() {}
#[get("/b")]
fn b() {}
#[launch]
fn rocket() -> _ {
    rocket::build().mount(BASE, routes![a]).mount(uri!("/u"), routes![b])
}
`, want: "GET /api/a; GET /u/b"},
	{name: "routes from another module", src: `== src/main.rs
#[macro_use] extern crate rocket;
mod users;
mod posts;
#[launch]
fn rocket() -> _ {
    rocket::build()
        .mount("/users", users::routes())
        .mount("/posts", posts::all_routes())
}
== src/users.rs
#[get("/<id>")]
fn show(id: u8) {}
#[post("/")]
fn make() {}
pub fn routes() -> Vec<rocket::Route> {
    routes![show, make]
}
== src/posts/mod.rs
#[get("/<id>")]
fn show(id: u8) {}
pub fn all_routes() -> Vec<rocket::Route> {
    let mut r = routes![show];
    r
}
`, want: "GET /users/<id>; POST /users; GET /posts/<id>"},
	{name: "stage", src: `== src/main.rs
#[macro_use] extern crate rocket;
mod json;
#[launch]
fn rocket() -> _ {
    rocket::build().attach(json::stage())
}
== src/json.rs
use rocket::fairing::AdHoc;
#[get("/<id>")]
fn show(id: u8) {}
pub fn stage() -> AdHoc {
    AdHoc::on_ignite("JSON", |rocket| async {
        rocket.mount("/json", routes![show])
    })
}
`, want: "GET /json/<id>"},
	{name: "mount not read", src: `== src/main.rs
#[macro_use] extern crate rocket;
#[get("/a")]
fn a() {}
#[launch]
fn rocket() -> _ {
    rocket::build().mount(cfg.base, routes![a])
}
`, want: "GET /…/a ?"},
	{name: "never mounted", src: `== src/main.rs
#[macro_use] extern crate rocket;
#[get("/a")]
fn a() {}
`, want: "GET /a ?"},
}

var axumStyles = []routeStyle{
	{name: "literal", src: `== src/main.rs
use axum::{routing::{get, post, delete, any}, Router};
async fn main() {
    let app = Router::new()
        .route("/a", get(h))
        .route("/b/{id}", get(h).post(h).delete(h))
        .route("/c", post(h).layer(x()))
        .route("/any", any(h));
}
async fn h() {}
`, want: "GET /a; GET /b/{id}; POST /b/{id}; DELETE /b/{id}; POST /c; ANY /any"},
	{name: "qualified and filtered methods", src: `== src/main.rs
use axum::{routing, routing::{on, MethodFilter}, Router};
async fn main() {
    let app = Router::new()
        .route("/a", axum::routing::get(h))
        .route("/b", routing::put(h))
        .route("/c", on(MethodFilter::DELETE, h));
}
async fn h() {}
`, want: "GET /a; PUT /b; DELETE /c"},
	{name: "constant", src: `== src/main.rs
use axum::{routing::get, Router};
const USERS: &str = "/users";
async fn main() {
    let app = Router::new().route(USERS, get(h));
}
async fn h() {}
`, want: "GET /users"},
	{name: "several statements", src: `== src/main.rs
use axum::{routing::get, Router};
async fn main() {
    let mut app = Router::new();
    app = app.route("/a", get(h));
    let users = Router::new().route("/{id}", get(h));
    app = app.nest("/users", users);
}
async fn h() {}
`, want: "GET /a; GET /users/{id}"},
	{name: "nested inline", src: `== src/main.rs
use axum::{routing::get, Router};
async fn main() {
    let app = Router::new()
        .nest("/api", Router::new()
            .route("/x", get(h))
            .nest("/v1", Router::new().route("/y", get(h))));
}
async fn h() {}
`, want: "GET /api/x; GET /api/v1/y"},
	{name: "routers from other files", src: `== src/main.rs
use axum::Router;
mod users;
mod orders;
async fn main() {
    let app = Router::new()
        .nest("/api", api());
}
fn api() -> Router {
    Router::new()
        .nest("/users", users::router())
        .merge(orders::routes(state))
}
== src/users.rs
use axum::{routing::get, Router};
pub fn router() -> Router {
    Router::new().route("/{id}", get(h))
}
async fn h() {}
== src/orders.rs
use axum::{routing::get, Router};
pub fn routes(state: S) -> Router<S> {
    Router::new().route("/orders", get(h)).with_state(state)
}
async fn h() {}
`, want: "GET /api/users/{id}; GET /api/orders"},
	{name: "prefix not read", src: `== src/main.rs
use axum::{routing::get, Router};
async fn main() {
    let app = Router::new().nest(&cfg.base, users());
}
fn users() -> Router {
    Router::new().route("/x", get(h))
}
async fn h() {}
`, want: "GET /…/x ?"},
}

var actixStyles = []routeStyle{
	{name: "attributes", src: `== src/main.rs
use actix_web::{get, post, route, App};
#[get("/a")]
async fn a() -> String { String::new() }
#[post("/b/{id}")]
async fn b() -> String { String::new() }
#[route("/c", method = "GET", method = "HEAD")]
async fn c() -> String { String::new() }
#[actix_web::put("/d")]
async fn d() -> String { String::new() }
async fn main() {
    App::new().service(a).service(b).service(c).service(d);
}
`, want: "GET /a; POST /b/{id}; GET /c; PUT /d"},
	{name: "app routes and resources", src: `== src/main.rs
use actix_web::{web, App, HttpResponse};
async fn main() {
    App::new()
        .route("/a", web::get().to(h))
        .service(web::resource("/b").route(web::get().to(h)).route(web::post().to(h)))
        .service(web::resource("/c").to(h))
        .service(web::resource(["/d", "/e"]).route(web::delete().to(h)));
}
async fn h() {}
`, want: "GET /a; GET /b; POST /b; ANY /c; DELETE /d; DELETE /e"},
	{name: "constant", src: `== src/main.rs
use actix_web::{web, App};
const USERS: &str = "/users";
async fn main() {
    App::new()
        .route(USERS, web::get().to(h))
        .service(web::scope(USERS).route("/x", web::get().to(h)));
}
async fn h() {}
`, want: "GET /users; GET /users/x"},
	{name: "nested scopes", src: `== src/main.rs
use actix_web::{web, App};
async fn main() {
    App::new().service(
        web::scope("/api")
            .wrap(auth())
            .service(web::scope("/v1").route("/x", web::get().to(h)))
            .service(web::resource("/y").route(web::post().to(h))),
    );
}
async fn h() {}
`, want: "GET /api/v1/x; POST /api/y"},
	{name: "configure in another file", src: `== src/main.rs
use actix_web::{web, App};
mod users;
mod orders;
async fn main() {
    App::new()
        .service(web::scope("/api").configure(users::config))
        .configure(orders::config);
}
== src/users.rs
use actix_web::{get, web};
#[get("/users/{id}")]
async fn show() {}
async fn list() {}
pub fn config(cfg: &mut web::ServiceConfig) {
    cfg.service(show)
        .service(web::resource("/users").route(web::get().to(list)));
}
== src/orders.rs
use actix_web::web;
async fn list() {}
pub fn config(cfg: &mut web::ServiceConfig) {
    cfg.service(web::scope("/orders").route("", web::get().to(list)));
}
`, want: "GET /api/users/{id}; GET /api/users; GET /orders"},
	{name: "scope from a function", src: `== src/main.rs
use actix_web::{web, App};
mod users;
async fn main() {
    App::new().service(web::scope("/api").service(users::scope()));
}
== src/users.rs
use actix_web::{web, Scope};
async fn list() {}
pub fn scope() -> Scope {
    web::scope("/users").route("/all", web::get().to(list))
}
`, want: "GET /api/users/all"},
	{name: "scope not read", src: `== src/main.rs
use actix_web::{web, App};
async fn main() {
    App::new().service(web::scope(&cfg.base).route("/x", web::get().to(h)));
}
async fn h() {}
`, want: "GET /…/x ?"},
}

var ktorStyles = []routeStyle{
	{name: "literal", src: `== App.kt
package app
import io.ktor.server.routing.*
fun Application.module() {
    routing {
        get("/a") { call.respondText("x") }
        post("/b/{id}") { call.respondText("x") }
        get {
            call.respondText("root")
        }
    }
}
`, want: "GET /a; POST /b/{id}; GET /"},
	{name: "nested routes", src: `== App.kt
package app
import io.ktor.server.routing.*
fun Application.module() {
    routing {
        route("/api") {
            route("/users") {
                get { call.respondText("x") }
                get("/{id}") { call.respondText("x") }
            }
            authenticate("jwt") {
                delete("/x") { call.respondText("x") }
            }
        }
    }
}
`, want: "GET /api/users; GET /api/users/{id}; DELETE /api/x"},
	{name: "method given apart", src: `== App.kt
package app
import io.ktor.server.routing.*
fun Application.module() {
    routing {
        route("/a", HttpMethod.Get) {
            handle { call.respondText("x") }
        }
        route("/b") {
            method(HttpMethod.Post) {
                handle { call.respondText("x") }
            }
        }
    }
}
`, want: "GET /a; POST /b"},
	{name: "constants", src: `== App.kt
package app
import io.ktor.server.routing.*
import app.paths.USERS
const val BASE = "/api"
fun Application.module() {
    routing {
        route(BASE) {
            get("$BASE/x") { call.respondText("x") }
            get(USERS) { call.respondText("x") }
            get(Paths.ORDERS) { call.respondText("x") }
        }
    }
}
== Paths.kt
package app
object Paths {
    const val ORDERS = "/orders"
}
== paths/P.kt
package app.paths
const val USERS = "/users"
`, want: "GET /api/api/x; GET /api/users; GET /api/orders"},
	{name: "extension functions", src: `== App.kt
package app
import io.ktor.server.routing.*
fun Application.module() {
    routing {
        route("/api") {
            userRoutes()
        }
        orderRoutes()
    }
}
== Users.kt
package app
import io.ktor.server.routing.*
fun Route.userRoutes() {
    route("/users") {
        get("/{id}") { call.respondText("x") }
    }
}
fun Route.orderRoutes() {
    get("/orders") { call.respondText("x") }
}
`, want: "GET /api/users/{id}; GET /orders"},
	{name: "sockets", src: `== App.kt
package app
import io.ktor.server.routing.*
import io.ktor.server.websocket.*
fun Application.module() {
    routing {
        route("/api") {
            webSocket("/live") { }
        }
    }
}
`, want: "WS /api/live"},
	{name: "type-safe resources", src: `== App.kt
package app
import io.ktor.resources.*
import io.ktor.server.resources.*
import io.ktor.server.routing.*
@Resource("/articles")
class Articles(val sort: String? = "new") {
    @Resource("{id}")
    class Id(val parent: Articles = Articles(), val id: Long)
}
fun Application.module() {
    routing {
        get<Articles> { a -> call.respondText("x") }
        delete<Articles.Id> { a -> call.respondText("x") }
    }
}
`, want: "GET /articles; DELETE /articles/{id}"},
}

var vaporStyles = []routeStyle{
	{name: "literal", src: `== routes.swift
import Vapor
func routes(_ app: Application) throws {
    app.get("a") { req in "x" }
    app.post("b", ":id") { req -> String in "x" }
    app.get { req in "root" }
    app.on(.PATCH, "c", body: .stream) { req in "x" }
    app.get("d", use: show)
}
`, want: "GET /a; POST /b/:id; GET /; PATCH /c; GET /d"},
	{name: "groups", src: `== routes.swift
import Vapor
func routes(_ app: Application) throws {
    let users = app.grouped("users")
    users.get(":id") { req in "x" }
    app.group("api", "v1") { v1 in
        v1.get("x") { req in "x" }
        v1.group("in") { inner in
            inner.delete("y") { req in "x" }
        }
    }
    let secure = users.grouped(Auth()).grouped("s")
    secure.get("z") { req in "x" }
}
`, want: "GET /users/:id; GET /api/v1/x; DELETE /api/v1/in/y; GET /users/s/z"},
	{name: "chained group", src: `== routes.swift
import Vapor
func routes(_ app: Application) throws {
    app.grouped("a").grouped("b").get("c") { req in "x" }
}
`, want: "GET /a/b/c"},
	{name: "constant", src: `== routes.swift
import Vapor
let base = "base"
enum Paths {
    static let users = "users"
}
func routes(_ app: Application) throws {
    app.grouped("\(base)").get("x") { req in "x" }
    app.get(Paths.users) { req in "x" }
}
`, want: "GET /base/x; GET /users"},
	{name: "route collection", src: `== UserController.swift
import Vapor
struct UserController: RouteCollection {
    func boot(routes: RoutesBuilder) throws {
        let users = routes.grouped("users")
        users.get(use: index)
        users.post(use: create)
        users.group(":id") { user in
            user.get(use: show)
        }
    }
    func index(req: Request) throws -> String { "" }
    func create(req: Request) throws -> String { "" }
    func show(req: Request) throws -> String { "" }
}
== routes.swift
import Vapor
func routes(_ app: Application) throws {
    try app.register(collection: UserController())
}
`, want: "GET /users; POST /users; GET /users/:id"},
	{name: "collection under a group", src: `== UserController.swift
import Vapor
struct UserController: RouteCollection {
    func boot(routes: RoutesBuilder) throws {
        routes.get("me", use: show)
    }
    func show(req: Request) throws -> String { "" }
}
== routes.swift
import Vapor
func routes(_ app: Application) throws {
    let api = app.grouped("api")
    try api.register(collection: UserController())
}
`, want: "GET /api/me"},
	{name: "sockets", src: `== routes.swift
import Vapor
func routes(_ app: Application) throws {
    app.webSocket("live") { req, ws in }
}
`, want: "WS /live"},
}
