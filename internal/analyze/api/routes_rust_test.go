package api

import "testing"

func TestActixPathAttr(t *testing.T) {
	src := "use actix_web::Responder;\n\n#[actix_web::get(\"/api/items\")]\nasync fn list() -> impl Responder { \"\" }\n"
	rs := Extract("src/h.rs", []byte(src))
	wantRoutes(t, rs, "GET /api/items")
	if rs[0].Framework != FrameworkRustActix || rs[0].Handler != "list" {
		t.Fatalf("got %#v", rs[0])
	}
}

func TestRocketLabelled(t *testing.T) {
	src := "use rocket::serde::json::Json;\n\n#[get(\"/items/<id>\")]\nfn one(id: u32) {}\n\n#[post(\"/items\", data = \"<form>\")]\nfn add() {}\n\n#[rocket::delete(\"/items/<id>\")]\nfn del() {}\n"
	rs := Extract("src/main.rs", []byte(src))
	wantRoutes(t, rs, "GET /items/<id>", "POST /items", "DELETE /items/<id>")
	for _, r := range rs {
		if r.Framework != FrameworkRustRocket {
			t.Fatalf("framework %q", r.Framework)
		}
	}
}
