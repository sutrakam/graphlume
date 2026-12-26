package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ktor mvc-web Routing.kt: configureRouting declares `post("cancel") { ...
// WishController().deleteFromWishList(id) ... }`. The literal is the route's
// handler, a symbol named "(inline handler line 36)" that holds the call.
// explore and callees of configureRouting answered 0 callees, and the route
// listed no callee, once the literal held its calls (it was 1 before, from
// configureRouting). The same shape lost AsTodoItem from minimal-API MapTodos.
func seedInlineHandler(ctx context.Context, reg *registry.Registry, runID int64) {
	b := &indexBuilder{}
	b.file("Routing.kt", "kotlin", 60,
		fn("configureRouting", 14, 49),
		fn("(inline handler line 36)", 36, 41),
		typ("POST /wish/cancel", model.KindEndpoint, 36, 36))
	b.file("WishController.kt", "kotlin", 40, fn("deleteFromWishList", 10, 20))
	b.edge(symKey("Routing.kt", "POST /wish/cancel", 36), symKey("Routing.kt", "(inline handler line 36)", 36),
		model.EdgeExposes, model.ConfidenceHigh, "Routing.kt", 36)
	b.edge(symKey("Routing.kt", "(inline handler line 36)", 36), symKey("WishController.kt", "deleteFromWishList", 10),
		model.EdgeCalls, model.ConfidenceHigh, "Routing.kt", 39)
	b.wellBound("kotlin", ".kt")
	b.seed(ctx, reg, runID)
}

func TestTheCallsOfAnInlineHandlerAreListedWithItsRouteAndItsDeclaringFunction(t *testing.T) {
	fs := newFullServer(t, seedInlineHandler)
	const callee = "deleteFromWishList  Routing.kt:39"

	text, _ := answer(t, fs.sess, "endpoints", map[string]any{"query": "/wish/cancel"})
	if !strings.Contains(text, callee) || !strings.Contains(text, "called by the inline handler of POST /wish/cancel") {
		t.Errorf("the route answer lacks its inline handler's callee:\n%s", text)
	}

	text, _ = answer(t, fs.sess, "explore", map[string]any{"name": "configureRouting"})
	for _, want := range []string{
		"deleteFromWishList  :39",
		"called by the inline handler of POST /wish/cancel, a route configureRouting declares",
		"endpoint POST /wish/cancel  :36",
		"and 1 more in the inline handlers of the routes it declares",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("explore(configureRouting) lacks %q:\n%s", want, text)
		}
	}

	text, _ = answer(t, fs.sess, "callees", map[string]any{"name": "configureRouting"})
	if !strings.Contains(text, callee) || !strings.Contains(text, "make 1 more") {
		t.Errorf("callees(configureRouting) lacks the inline handler's call:\n%s", text)
	}

	// The handler's own answer is unchanged: its call is its own callee, once.
	text, _ = answer(t, fs.sess, "callees", map[string]any{"name": "(inline handler line 36)"})
	if strings.Count(text, callee) != 1 {
		t.Errorf("callees of the inline handler should list its call once:\n%s", text)
	}
}
