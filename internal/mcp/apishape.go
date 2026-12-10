package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/shape"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The shape_check and api_impact actions. Both start from a route and the
// outbound calls the index bound to it. shape_check compares the fields the
// handler writes with the properties each consumer reads; api_impact lists
// the consumers a change to the route reaches. Both read the index's copy of
// the text and write nothing.

type apiShapeArgs struct {
	Route string // part of the route's signature: "GET /users/{id}", "/users"
	Limit int
}

// routeConsumers is one route with its handler and the calls bound to it.
type routeConsumers struct {
	ep        registry.Endpoint
	consumers []registry.ClientCallUsage
	tests     int // consumers in test files, left out
}

// apiRoutes finds the routes matching args and the calls bound to each. A
// non-nil result is an answer to return as it stands.
func (s *Server) apiRoutes(ctx context.Context, req *sdk.CallToolRequest, args apiShapeArgs, action string) (int64, *Response, []routeConsumers, *sdk.CallToolResult, error) {
	q := strings.ToLower(strings.TrimSpace(args.Route))
	if q == "" || args.Limit < 0 {
		res, _, err := failWith("invalid_argument",
			fmt.Sprintf("Pass the route in name or query for '%s', for example \"GET /users/{id}\" or \"/users\".", action),
			"%s needs a route", action)
		return 0, nil, nil, res, err
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		res, _, err := s.noRun(ctx, req, err)
		return 0, nil, nil, res, err
	}
	resp := &Response{IndexRevision: runID, IndexStatus: status}
	eps, err := s.endpointReport(ctx, runID)
	if err != nil {
		res, _, err := failFrom(err, "%s: %v", action, err)
		return 0, nil, nil, res, err
	}
	calls, err := s.deps.Registry.ClientCallReport(ctx, runID)
	if err != nil {
		res, _, err := failFrom(err, "%s: %v", action, err)
		return 0, nil, nil, res, err
	}
	byEp := map[int64][]registry.ClientCallUsage{}
	for _, c := range calls {
		if c.EndpointID != 0 {
			byEp[c.EndpointID] = append(byEp[c.EndpointID], c)
		}
	}
	limit := args.Limit
	if limit == 0 || limit > s.limits.MaxItems {
		limit = s.limits.MaxItems
	}
	var out []routeConsumers
	seen := map[string]bool{}
	for _, e := range eps {
		if capability.IsTestPath(e.FilePath) || !strings.Contains(strings.ToLower(e.Signature), q) {
			continue
		}
		if k := fmt.Sprintf("%s|%s|%d", e.Signature, e.FilePath, e.Line); seen[k] {
			continue
		} else {
			seen[k] = true
		}
		rc := routeConsumers{ep: e}
		for _, c := range byEp[e.SymbolID] {
			if capability.IsTestPath(c.FilePath) {
				rc.tests++
				continue
			}
			rc.consumers = append(rc.consumers, c)
		}
		out = append(out, rc)
		if len(out) == limit {
			resp.markTruncated(fmt.Sprintf("showing the first %d matching route(s)", limit))
			break
		}
	}
	if len(out) == 0 {
		resp.Summary = fmt.Sprintf("No route matching %q is indexed. That is not proof there is none; check the spelling against the endpoints action.", args.Route)
		return runID, resp, nil, nil, nil
	}
	return runID, resp, out, nil, nil
}

// handlerResponse reads the handler's text and returns the fields it writes.
func (s *Server) handlerResponse(ctx context.Context, runID int64, e registry.Endpoint) (fields []string, why string) {
	if e.HandlerID == 0 {
		return nil, "the route has no bound handler"
	}
	ps, err := s.deps.Registry.PlacedSymbols(ctx, runID, []int64{e.HandlerID})
	if err != nil || len(ps) == 0 {
		return nil, "the handler's definition could not be read"
	}
	body, ok := s.symbolText(ctx, runID, ps[0])
	if !ok {
		return nil, "the index holds no text for the handler's file"
	}
	lookup := func(name string) string {
		named, err := s.deps.Registry.PlacedSymbolsNamed(ctx, runID, name)
		if err != nil {
			return ""
		}
		for _, p := range named {
			if p.Kind == model.KindFunction || p.Kind == model.KindMethod {
				continue
			}
			if t, ok := s.symbolText(ctx, runID, p); ok {
				return t
			}
		}
		return ""
	}
	f, ok := shape.ResponseFields(body, lookup)
	if !ok {
		return nil, "the handler's response is not a struct or object literal the text shows"
	}
	return f, ""
}

// symbolText is the text of a symbol's lines in its file.
func (s *Server) symbolText(ctx context.Context, runID int64, p registry.PlacedSymbol) (string, bool) {
	text, ok, err := s.deps.Registry.FileText(ctx, runID, p.Path)
	if err != nil || !ok {
		return "", false
	}
	lines := strings.Split(text, "\n")
	a, b := max(p.Range.Start.Line, 1), p.Range.End.Line
	if b < a || b > len(lines) {
		b = min(len(lines), a+80)
	}
	return strings.Join(lines[a-1:b], "\n"), true
}

func (s *Server) shapeCheckAction(ctx context.Context, req *sdk.CallToolRequest, args apiShapeArgs) (*sdk.CallToolResult, *Response, error) {
	runID, resp, routes, res, err := s.apiRoutes(ctx, req, args, "shape_check")
	if res != nil || err != nil {
		return res, nil, err
	}
	if routes == nil {
		return s.reply(ctx, req, resp)
	}
	mismatches, unknown := 0, 0
	for _, rc := range routes {
		e := rc.ep
		fields, why := s.handlerResponse(ctx, runID, e)
		if fields == nil {
			unknown++
			resp.Items = append(resp.Items, Item{Kind: "shape_unknown", Name: e.Signature, Path: e.FilePath, Line: e.Line,
				Why: "UNKNOWN: " + why + ", so its consumers cannot be compared"})
			continue
		}
		for _, c := range rc.consumers {
			text, ok, _ := s.deps.Registry.FileText(ctx, runID, c.FilePath)
			if !ok {
				continue
			}
			reads := shape.Reads(text, c.Line)
			for _, m := range shape.Compare(fields, reads, strings.HasSuffix(c.FilePath, ".go")) {
				mismatches++
				why := fmt.Sprintf("reads %q, which %s does not send (it sends: %s)", m.Name, e.Signature, strings.Join(fields, ", "))
				if m.Renamed != "" {
					why += fmt.Sprintf("; renamed? the response has %q", m.Renamed)
				}
				resp.Items = append(resp.Items, Item{Kind: "shape_mismatch", Name: m.Name, Path: filepath.ToSlash(c.FilePath), Line: m.Line,
					Confidence: string(model.ConfidenceMedium), Why: why})
			}
		}
	}
	resp.Summary = fmt.Sprintf("%d field read(s) with no matching response field across %d route(s).", mismatches, len(routes))
	if unknown > 0 {
		note := fmt.Sprintf("%d route(s) are unchecked: their response shape is not in the text.", unknown)
		if mismatches == 0 {
			// Nothing found and nothing checkable is not a clean pass: the
			// lead says so, and the verdict is graded from the same level.
			resp.Reliability = &Reliability{Level: ReliabilityNone, Lead: note}
		} else {
			resp.Summary += " " + note
		}
	}
	resp.Notes = append(resp.Notes,
		"Fields are compared as written in source: the handler's struct tags or object literal against property reads on the value each consumer's request produced. Nested fields, spread values and reads through helper functions are not followed, so a clean result is not proof the shapes agree.")
	return s.reply(ctx, req, resp)
}

func (s *Server) apiImpactAction(ctx context.Context, req *sdk.CallToolRequest, args apiShapeArgs) (*sdk.CallToolResult, *Response, error) {
	runID, resp, routes, res, err := s.apiRoutes(ctx, req, args, "api_impact")
	if res != nil || err != nil {
		return res, nil, err
	}
	if routes == nil {
		return s.reply(ctx, req, resp)
	}
	total := 0
	for _, rc := range routes {
		e := rc.ep
		handler := e.HandlerOwner
		if handler == "" {
			handler = "no bound handler"
		}
		why := fmt.Sprintf("handler: %s; %d consumer(s) in the repository", handler, len(rc.consumers))
		if fields, _ := s.handlerResponse(ctx, runID, e); fields != nil {
			why += "; sends: " + strings.Join(fields, ", ")
		}
		if rc.tests > 0 {
			why += fmt.Sprintf("; %d more in test files, not listed", rc.tests)
		}
		resp.Items = append(resp.Items, Item{Kind: "route", Name: e.Signature, Path: e.FilePath, Line: e.Line,
			Confidence: string(model.ConfidenceMedium), Why: why})
		for _, c := range rc.consumers {
			total++
			who := c.Caller
			if who == "" {
				who = "top level"
			}
			resp.Items = append(resp.Items, Item{Kind: "consumer", Name: who, Path: filepath.ToSlash(c.FilePath), Line: c.Line,
				Confidence: string(model.ConfidenceMedium), Why: fmt.Sprintf("calls %s %s via %s (%s)", c.Method, c.Path, c.Client, c.Binding)})
		}
	}
	resp.Summary = fmt.Sprintf("%d route(s) match; a change to them reaches %d consumer(s) in this repository.", len(routes), total)
	resp.Notes = append(resp.Notes,
		"Consumers are the outbound HTTP calls the index bound to the route inside this repository. Callers in other repositories, and calls built from dynamic paths, are not listed; run estate for those.")
	return s.reply(ctx, req, resp)
}
