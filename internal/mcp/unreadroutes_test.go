package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// The endpoints answer says which routes were not fully read and never calls
// one of them high, however sure its handler is.
func TestEndpointsAnswerSaysWhatWasNotRead(t *testing.T) {
	fs := newFullServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		b := &indexBuilder{}
		b.file("routes.go", "go", 20, typ("GET /…/me", model.KindEndpoint, 8, 8), typ("GET /ok", model.KindEndpoint, 9, 9))
		b.file("users.go", "go", 40, fn("Me", 5, 10), fn("Ok", 20, 25))
		b.edge(symKey("routes.go", "GET /…/me", 8), symKey("users.go", "Me", 5), model.EdgeExposes, model.ConfidenceHigh, "routes.go", 8)
		b.edge(symKey("routes.go", "GET /ok", 9), symKey("users.go", "Ok", 20), model.EdgeExposes, model.ConfidenceHigh, "routes.go", 9)
		b.wellBound("go", ".go")
		b.seed(ctx, reg, runID)
		syms, err := reg.Symbols(ctx, runID)
		if err != nil {
			panic(err)
		}
		for _, s := range syms {
			if s.Name == "GET /…/me" {
				if err := reg.SetEndpointDocs(ctx, map[int64]string{s.ID: api.UnreadPrefixDoc}); err != nil {
					panic(err)
				}
			}
		}
	})
	text, _ := answer(t, fs.sess, "endpoints", map[string]any{})
	if !strings.Contains(text, api.UnreadPrefixDoc) || !strings.Contains(text, "1 endpoint(s) were not fully read") {
		t.Errorf("the answer does not say what was not read:\n%s", text)
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, "GET /…/me") && strings.Contains(l, "high") {
			t.Errorf("a route not fully read is called high: %s", l)
		}
	}
}
