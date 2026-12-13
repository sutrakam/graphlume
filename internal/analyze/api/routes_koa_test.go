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
// lines — unprefixed and labelled Express. Extract must therefore relabel
// rather than add, or every Koa route would be reported twice.
func TestExpressExtractorSeesKoaRouterCalls(t *testing.T) {
	wantFacts(t, extractExpress(strings.Split(koaSrc, "\n")),
		"7 GET /:id express high show",
		"8 POST / express high create",
		"9 GET user-orders express high listOrders",
	)
}
