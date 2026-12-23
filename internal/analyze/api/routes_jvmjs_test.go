package api

import "testing"

func TestJAXRSRoutes(t *testing.T) {
	src := `package com.shop;

import jakarta.ws.rs.GET;
import jakarta.ws.rs.POST;
import jakarta.ws.rs.Path;

@Path("/orders")
public class OrderResource {

    @GET
    public List<Order> list() { return null; }

    @GET
    @Path("/{id}")
    public Order one(@PathParam("id") long id) { return null; }

    @POST
    @Path("pay")
    public void pay() {}

    @Path("/items")
    public ItemResource items() { return null; } // sub-resource locator, no verb
}`
	routes := Extract("OrderResource.java", []byte(src))
	assertRoute(t, routes, "GET /orders", "list")
	assertRoute(t, routes, "GET /orders/{id}", "one")
	assertRoute(t, routes, "POST /orders/pay", "pay")
	if len(routes) != 3 {
		t.Errorf("got %v", signatures(routes))
	}
	for _, r := range routes {
		if r.Framework != FrameworkJAXRS {
			t.Errorf("%s framework = %s", r.Signature(), r.Framework)
		}
	}
}

func TestMicronautRoutes(t *testing.T) {
	src := `package com.shop;

import io.micronaut.http.annotation.Controller;
import io.micronaut.http.annotation.Get;
import io.micronaut.http.annotation.Post;

@Controller("/books")
public class BookController {
    @Get
    public List<Book> all() { return null; }

    @Get("/{id}")
    public Book show(Long id) { return null; }

    @Post(uri = "/new", consumes = "application/json")
    public void create() {}
}`
	routes := Extract("BookController.java", []byte(src))
	assertRoute(t, routes, "GET /books", "all")
	assertRoute(t, routes, "GET /books/{id}", "show")
	assertRoute(t, routes, "POST /books/new", "create")
	if len(routes) != 3 {
		t.Errorf("got %v", signatures(routes))
	}
	if routes[0].Framework != FrameworkMicronaut {
		t.Errorf("framework = %s", routes[0].Framework)
	}
}

func TestKtorRoutes(t *testing.T) {
	src := `package com.shop

import io.ktor.server.routing.*

fun Application.module() {
    routing {
        get("/health") { call.respondText("ok") }
        route("/users") {
            get { call.respond(users) }
            post("/{id}") {
                call.respond(1)
            }
            authenticate("a") {
                delete("/{id}") { }
            }
        }
    }
}

fun Route.orderRoutes() {
    get("/orders") { }
}

fun other(m: Map<String, String>) {
    m.get("k")
    get("/not-a-route") { }
}
`
	routes := Extract("App.kt", []byte(src))
	assertRoute(t, routes, "GET /health", "")
	assertRoute(t, routes, "GET /users", "")
	assertRoute(t, routes, "POST /users/{id}", "")
	assertRoute(t, routes, "DELETE /users/{id}", "")
	assertRoute(t, routes, "GET /orders", "")
	if len(routes) != 5 {
		t.Errorf("got %v", signatures(routes))
	}
	// A Ktor handler is the trailing lambda: each route carries its span so
	// what the lambda calls is attributed to the route.
	spans := map[string][2]int{}
	for _, r := range routes {
		spans[r.Signature()] = [2]int{r.InlineStart, r.InlineEnd}
	}
	for sig, want := range map[string][2]int{
		"GET /health": {7, 7}, "GET /users": {9, 9}, "POST /users/{id}": {10, 12},
		"DELETE /users/{id}": {14, 14}, "GET /orders": {21, 21},
	} {
		if spans[sig] != want {
			t.Errorf("%s handler span = %v, want %v", sig, spans[sig], want)
		}
	}
}

func TestKtorRequiresImport(t *testing.T) {
	src := "fun f() {\n    routing {\n        get(\"/x\") { }\n    }\n}\n"
	if r := Extract("A.kt", []byte(src)); len(r) != 0 {
		t.Errorf("got %v", signatures(r))
	}
}

func TestFastifyRouteObject(t *testing.T) {
	src := `const fastify = require('fastify')()

fastify.route({
  method: 'GET',
  url: '/ping',
  handler: pingHandler,
})

fastify.route({
  method: ['POST', 'PUT'],
  url: '/items/:id',
  schema: { params: { type: 'object' } },
  handler: async (req, reply) => { return {} },
})

other.route({ method: 'GET' })
`
	routes := Extract("server.js", []byte(src))
	assertRoute(t, routes, "GET /ping", "pingHandler")
	assertRoute(t, routes, "POST /items/:id", "")
	assertRoute(t, routes, "PUT /items/:id", "")
	if len(routes) != 3 {
		t.Errorf("got %v", signatures(routes))
	}
	for _, r := range routes {
		if r.Framework != FrameworkFastify {
			t.Errorf("%s framework = %s", r.Signature(), r.Framework)
		}
	}
}

func TestFastifyRouteNeedsFastifyImport(t *testing.T) {
	src := "router.route({\n  method: 'GET',\n  url: '/x',\n  handler: h,\n})\n"
	if r := Extract("a.js", []byte(src)); len(r) != 0 {
		t.Errorf("got %v", signatures(r))
	}
}
