package api

import "testing"

// rustfmt puts a long .route( call's path on its own line; the old reader
// matched `.route("` on one line and lost the route.
func TestAxumMultiLineRouteAndNest(t *testing.T) {
	src := `use axum::{routing::{get, delete}, Router};

pub fn router() -> Router {
    Router::new()
        .route(
            "/api/articles/:slug/comments",
            get(get_article_comments).post(add_comment),
        )
        .route(
            "/api/articles/:slug/comments/:comment_id",
            delete(delete_comment),
        )
        .nest("/v2", Router::new().route("/ping", get(|| async { "pong" })))
}
`
	got := Extract("src/http/articles/comments.rs", []byte(src))
	wantFacts(t, got,
		"5 GET /api/articles/:slug/comments rust-axum high get_article_comments",
		"5 POST /api/articles/:slug/comments rust-axum high add_comment",
		"9 DELETE /api/articles/:slug/comments/:comment_id rust-axum high delete_comment",
		"13 GET /v2/ping rust-axum high",
	)
	for _, r := range got {
		if r.Line == 13 && r.InlineStart != 13 {
			t.Errorf("closure handler span = %d-%d, want 13-13", r.InlineStart, r.InlineEnd)
		}
	}
}

// Actix's builder: nested web::scope prefixes and get().to(handler).
func TestActixBuilderScopes(t *testing.T) {
	src := `use actix_web::web;
use actix_web::web::{delete, get, post};

pub fn api(cfg: &mut web::ServiceConfig) {
    cfg.service(
        web::scope("/api")
            .service(
                web::scope("/tags").route("", get().to(app::features::tag::controllers::index)),
            )
            .service(
                web::scope("/articles")
                    .route("/feed", get().to(app::features::article::controllers::feed))
                    .service(
                        web::scope("/{slug}/comments")
                            .route(
                                "/{comment_id}",
                                delete()
                                    .to(app::features::comment::controllers::delete),
                            ),
                    ),
            )
            .service(web::resource("/health").route(web::get().to(health))),
    );
}
`
	wantFacts(t, Extract("src/app/drivers/routes.rs", []byte(src)),
		"8 GET /api/tags rust-actix high app::features::tag::controllers::index",
		"12 GET /api/articles/feed rust-actix high app::features::article::controllers::feed",
		"15 DELETE /api/articles/{slug}/comments/{comment_id} rust-actix high app::features::comment::controllers::delete",
		"22 GET /api/health rust-actix high health",
	)
}
