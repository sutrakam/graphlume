package mcp

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Calls made in an inline handler
//
// A route whose handler is a function literal written in the route call
// (`post("cancel") { ... }` in Ktor, `app.MapPost("/", async (db) => ...)`,
// `r.GET("/ping", func(c *gin.Context) { ... })`) has a symbol of its own for
// that literal, named "(inline handler line N)", and the calls in the literal
// are that symbol's. That is right for the route, whose handler is the
// literal, and it leaves the function the routes are declared in with none of
// them: explore and callees of configureRouting answered 0 callees where they
// had listed the four WishController calls the routes make, and the route
// itself listed no callee at all, the handler having no name to look up. So
// the route answer lists its inline handler's callees, and an answer about
// the declaring function lists the inline handlers it declares with theirs,
// each row saying which route's handler makes the call.

// inlineHandlerPrefix is how the name of an inline handler symbol begins
// (api.InlineHandlerName).
const inlineHandlerPrefix = "(inline handler line "

// isInlineHandler reports whether an endpoint's handler is a function literal
// written in the route call.
func isInlineHandler(e registry.Endpoint) bool {
	return e.HandlerID != 0 && strings.HasPrefix(e.Handler, inlineHandlerPrefix)
}

// declaredInlineIn reports whether an endpoint is declared inside target with
// an inline handler other than target itself.
func declaredInlineIn(e registry.Endpoint, target registry.SymbolHit) bool {
	return isInlineHandler(e) && e.HandlerID != target.ID && e.FilePath == target.FilePath &&
		e.Line >= target.StartLine && e.Line <= target.EndLine
}

// inlineCalleeItems lists, for each endpoint whose inline handler is declared
// inside target (or, with target zero, for the endpoints given), up to limit
// calls the handler makes. total counts every such call.
func (s *Server) inlineCalleeItems(ctx context.Context, runID int64, endpoints []registry.Endpoint, target *registry.SymbolHit,
	minConf model.Confidence, limit int) (items []Item, total int, err error) {
	filter := registry.EdgeFilter{MinConfidence: minConf, Kinds: []string{string(model.EdgeCalls)}}
	seen := map[int64]bool{}
	for _, e := range endpoints {
		if !isInlineHandler(e) || seen[e.HandlerID] || (target != nil && !declaredInlineIn(e, *target)) {
			continue
		}
		seen[e.HandlerID] = true
		edges, n, err := s.deps.Registry.EdgePage(ctx, runID, e.HandlerID, false, limit, 0, filter)
		if err != nil {
			return items, total, err
		}
		total += n
		why := "called by the inline handler of " + e.Signature
		if target != nil {
			why += ", a route " + target.Name + " declares"
		}
		for _, h := range edges {
			if len(items) >= limit {
				break
			}
			items = append(items, Item{
				Kind:       "callee",
				Name:       cmp.Or(h.DstQualified, h.DstName),
				Path:       h.EvidenceFile,
				Line:       h.EvidenceLine,
				Confidence: h.Confidence,
				Source:     h.Source,
				Why:        fmt.Sprintf("%s (%s)", why, h.Confidence),
			})
		}
	}
	return items, total, nil
}
