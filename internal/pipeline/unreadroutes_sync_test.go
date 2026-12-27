package pipeline

import (
	"context"
	"sort"
	"strings"
	"testing"
)

// noted renders the harness's endpoints as "GET /x high", with " ?" after one
// that carries a note.
func (h *harness) noted() string {
	h.t.Helper()
	ctx := context.Background()
	eps, err := h.reg.EndpointReport(ctx, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, e := range eps {
		sym, _, err := h.reg.SymbolByID(ctx, h.runID, e.SymbolID)
		if err != nil {
			h.t.Fatal(err)
		}
		s := e.Signature + " " + string(sym.Confidence)
		if e.Note != "" {
			s += " ?"
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// TestAMountNoteFollowsTheMount: editing only the mounting file gives the
// routes of another file their note and takes it back, with the confidence it
// lowered; and a pass run again changes nothing.
func TestAMountNoteFollowsTheMount(t *testing.T) {
	type step struct{ body, want string }
	for _, c := range []struct {
		name, file string
		tree       map[string]string
		steps      []step
	}{
		{"express", "app.js", map[string]string{
			"users.js": "const express = require('express');\nconst router = express.Router();\nrouter.get('/:id', (req, res) => res.end());\nmodule.exports = router;\n"},
			[]step{
				{"const app = require('express')();\nconst users = require('./users');\napp.use('/u', users);\n", "GET /u/:id high"},
				{"const app = require('express')();\nconst users = require('./users');\napp.use(config.prefix, users);\n", "GET /…/:id medium ?"},
				{"const app = require('express')();\nconst users = require('./users');\napp.use('/a', users);\napp.use('/b', users);\n", "GET /:id medium ?"},
				{"const app = require('express')();\nconst users = require('./users');\napp.use('/v', users);\n", "GET /v/:id high"},
			}},
		{"ktor", "App.kt", map[string]string{
			"Users.kt": "import io.ktor.server.routing.*\nfun Route.users() {\n    get(\"/u\") { call.respondText(\"x\") }\n}\n"},
			[]step{
				{"import io.ktor.server.routing.*\nfun Application.m() { routing { route(cfg.p) { users() } } }\n", "GET /…/u medium ?"},
				{"import io.ktor.server.routing.*\nfun Application.m() { routing { route(\"/api\") { users() } } }\n", "GET /api/u high"},
			}},
		{"axum", "main.rs", map[string]string{
			"users.rs": "use axum::{routing::get, Router};\npub fn router() -> Router {\n    Router::new().route(\"/u\", get(u))\n}\nasync fn u() {}\n"},
			[]step{
				{"mod users;\nfn main() { let app = Router::new().nest(PREFIX, users::router()); }\n", "GET /…/u medium ?"},
				{"mod users;\nfn main() { let app = Router::new().nest(\"/api\", users::router()); }\n", "GET /api/u high"},
			}},
		{"laravel", "bootstrap/app.php", map[string]string{
			"routes/api.php": "<?php\nRoute::get('/orders', [C::class, 'index']);\n"},
			[]step{
				{"<?php\nreturn 1;\n", "GET /…/orders medium ?"},
				{"<?php\nreturn Application::configure()->withRouting(api: __DIR__.'/../routes/api.php');\n", "GET /api/orders high"},
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tree := map[string]string{c.file: c.steps[0].body}
			for p, b := range c.tree {
				tree[p] = b
			}
			h := newHarness(t, tree)
			if _, err := Resolve(context.Background(), h.reg, h.runID, ResolveOptions{}); err != nil {
				t.Fatal(err)
			}
			for i, s := range c.steps {
				if i > 0 {
					h.write(c.file, s.body)
					h.syncWith(EngineV2)
				}
				if got := h.noted(); got != s.want {
					t.Errorf("step %d: got %s, want %s", i, got, s.want)
				}
			}
			if err := RunWideBinders(context.Background(), h.reg, h.runID, ResolveOptions{}); err != nil {
				t.Fatal(err)
			}
			if got, want := h.noted(), c.steps[len(c.steps)-1].want; got != want {
				t.Errorf("run again: got %s, want %s", got, want)
			}
		})
	}
}
