package api

import (
	"strings"
	"testing"
)

const koaSrc = `const Koa = require('koa');
const Router = require('@koa/router');

const app = new Koa();
const router = new Router({ prefix: '/users' });

router.get('/:id', show);
router.post('/', create);
router.get('user-orders', '/:id/orders', listOrders);

app.use(router.routes());
`

// TestExpressExtractorSeesKoaRouterCalls is the probe: Koa's router has
// Express's call shape, so the Express scan alone already reports these
// lines — labelled Express. Extract must therefore relabel
// rather than add, or every Koa route would be reported twice.
func TestExpressExtractorSeesKoaRouterCalls(t *testing.T) {
	wantFacts(t, extractExpress(strings.Split(koaSrc, "\n")),
		"7 GET /users/:id express high show",
		"8 POST /users express high create",
		"9 GET /users/:id/orders express high listOrders",
	)
}

func TestKoaRoutes(t *testing.T) {
	wantFacts(t, Extract("src/users.js", []byte(koaSrc)),
		"7 GET /users/:id koa high show",
		"8 POST /users koa high create",
		"9 GET /users/:id/orders koa high listOrders",
	)
	exported := `import Router from 'koa-router';
const router = new Router();
router.prefix('/orders');
router.del('/:id', remove);
router.delete('/:id', remove);
export default router;
`
	// `router.del` is koa-router's spelling of DELETE: both lines declare
	// the route (the analysis collapses the duplicate by signature).
	wantFacts(t, Extract("src/orders.ts", []byte(exported)),
		"4 DELETE /orders/:id koa medium remove",
		"5 DELETE /orders/:id koa medium remove")
	// Without the Koa import the same calls stay Express routes, reported once.
	plain := strings.Replace(koaSrc, "require('@koa/router')", "require('./router')", 1)
	for _, r := range Extract("src/users.js", []byte(plain)) {
		if r.Framework == FrameworkKoa {
			t.Errorf("Koa route without a Koa import: %+v", r)
		}
	}
}
