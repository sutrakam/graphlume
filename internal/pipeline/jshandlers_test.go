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
		"src/routes/articles-router.js":          "const Router = require('koa-router');\nconst ctrl = require('../controllers').articles;\nconst router = new Router();\nrouter.get('/articles', ctrl.get);\nrouter.get('/articles/:slug/comments', ctrl.comments.get);\nmodule.exports = router.routes();\n",
		"src/controllers/index.js":               "const tags = require('./tags-controller');\nconst articles = require('./articles-controller');\n\nmodule.exports = {\n  tags,\n  articles,\n};\n",
		"src/controllers/tags-controller.js":     "module.exports = {\n  async get(ctx) {\n    ctx.body = {};\n  },\n};\n",
		"src/controllers/articles-controller.js": "module.exports = {\n  async get(ctx) {\n    ctx.body = [];\n  },\n\n  comments: {\n    async get(ctx) {\n      ctx.body = [];\n    },\n  },\n};\n",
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
		"src/routes/articles-router.js#GET /articles":                "src/controllers/articles-controller.js:get@2",
		"src/routes/articles-router.js#GET /articles/:slug/comments": "src/controllers/articles-controller.js:get@7",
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
