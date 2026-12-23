package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A koa route's handler named through a re-exporting index
// (`require('../controllers').tags` then `ctrl.get`) binds to the get of
// tags-controller.js, and `ctrl.comments.get` to the get written inside
// `comments: { }`, though every controller declares a get.
func TestJSHandlerBindsThroughImports(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/routes/tags-router.js":              "const Router = require('koa-router');\nconst ctrl = require('../controllers').tags;\nconst router = new Router();\nrouter.get('/tags', ctrl.get);\nmodule.exports = router.routes();\n",
		"src/routes/articles-router.js":          "const Router = require('koa-router');\nconst ctrl = require('../controllers').articles;\nconst router = new Router();\nrouter.get('/articles', ctrl.get);\nrouter.get('/articles/:slug/comments', ctrl.comments.get);\nrouter.post('/articles/:slug/notes', ctrl.notes.post);\nmodule.exports = router.routes();\n",
		"src/controllers/index.js":               "const tags = require('./tags-controller');\nconst articles = require('./articles-controller');\n\nmodule.exports = {\n  tags,\n  articles,\n};\n",
		"src/controllers/tags-controller.js":     "module.exports = {\n  async get(ctx) {\n    ctx.body = {};\n  },\n};\n",
		"src/controllers/notes-controller.js":    "module.exports = {\n  async post(ctx) {\n    ctx.body = {};\n  },\n};\n",
		"src/controllers/articles-controller.js": "const notes = require('./notes-controller');\nmodule.exports = {\n  async get(ctx) {\n    ctx.body = [];\n  },\n\n  comments: {\n    async get(ctx) {\n      ctx.body = [];\n    },\n  },\n  notes,\n};\n",
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	fqn, line := map[int64]string{}, map[int64]int{}
	for _, s := range syms {
		fqn[s.ID], line[s.ID] = s.FQN, s.Range.Start.Line
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, e := range edges {
		if e.Kind == model.EdgeExposes {
			got[fqn[e.SrcID]] = append(got[fqn[e.SrcID]], fqn[e.DstID]+"@"+itoa(line[e.DstID]))
		}
	}
	for ep, want := range map[string]string{
		"src/routes/tags-router.js#GET /tags":                        "src/controllers/tags-controller.js:get@2",
		"src/routes/articles-router.js#GET /articles":                "src/controllers/articles-controller.js:get@3",
		"src/routes/articles-router.js#GET /articles/:slug/comments": "src/controllers/articles-controller.js:get@8",
		"src/routes/articles-router.js#POST /articles/:slug/notes":   "src/controllers/notes-controller.js:post@2",
	} {
		sort.Strings(got[ep])
		if len(got[ep]) != 1 || got[ep][0] != want {
			t.Errorf("%s handlers = %v, want [%s]", ep, got[ep], want)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

// An Actix route's handler written as a module path binds to the function
// in that module's file, though another module declares a function of the
// same name.
func TestRustModulePathHandlerBinds(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/app/drivers/routes.rs":            "use actix_web::web;\nuse actix_web::web::get;\n\npub fn api(cfg: &mut web::ServiceConfig) {\n    cfg.service(\n        web::scope(\"/api\")\n            .service(web::scope(\"/tags\").route(\"\", get().to(app::features::tag::controllers::index)))\n            .service(web::scope(\"/users\").route(\"\", get().to(app::features::user::controllers::index))),\n    );\n}\n",
		"src/app/features/tag/controllers.rs":  "pub async fn index() -> String {\n    String::new()\n}\n",
		"src/app/features/user/controllers.rs": "pub async fn index() -> String {\n    String::new()\n}\n",
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	fqn := map[int64]string{}
	for _, s := range syms {
		fqn[s.ID] = s.FQN
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, e := range edges {
		if e.Kind == model.EdgeExposes {
			got[fqn[e.SrcID]] = append(got[fqn[e.SrcID]], fqn[e.DstID])
		}
	}
	for ep, want := range map[string]string{
		"src/app/drivers/routes.rs#GET /api/tags":  "src/app/features/tag/controllers.rs:index",
		"src/app/drivers/routes.rs#GET /api/users": "src/app/features/user/controllers.rs:index",
	} {
		if len(got[ep]) != 1 || got[ep][0] != want {
			t.Errorf("%s handlers = %v, want [%s]; all %v", ep, got[ep], want, got)
		}
	}
}
