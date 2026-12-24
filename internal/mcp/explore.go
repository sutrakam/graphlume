package mcp

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/capability/tests"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type exploreArgs struct {
	Name string `json:"name" jsonschema:"Symbol name to explore."`
	Path string `json:"path,omitempty" jsonschema:"File path to disambiguate symbol."`
	Line int    `json:"line,omitempty" jsonschema:"1-based line number for precise symbol selection."`
	minConfidenceArg
	Limit int `json:"limit,omitempty" jsonschema:"Maximum callers/callees to return (default 10)."`
	freshArg
	fieldsArg
}

func (s *Server) registerExplore(allowed map[string]bool) {
	descs := toolDescriptions()
	desc, ok := descs["explore"]
	if !ok {
		desc = "Deep-dive on a symbol in one call: returns its definition with verbatim line-numbered source excerpt, upstream callers (with confidence tiers: 'exact' vs 'heuristic'), downstream callees, blast-radius impact summary, and linked HTTP routes. An empty callers result is ambiguous — confirm with search before assuming a symbol is dead."
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "explore",
		Description: desc,
	}, s.exploreTool)
}

func (s *Server) exploreTool(ctx context.Context, req *sdk.CallToolRequest, args exploreArgs) (*sdk.CallToolResult, *Response, error) {
	return s.exploreSymbol(ctx, req, args)
}

func (s *Server) exploreSymbol(ctx context.Context, req *sdk.CallToolRequest, args exploreArgs) (*sdk.CallToolResult, *Response, error) {
	var err error
	if ctx, err = withFieldsArg(ctx, args.fieldsArg); err != nil {
		return failEcho("invalid_argument", "Pass valid fields (kind, symbol, fqn, path, line, evidence, confidence, source, why, excerpt).", "invalid fields"+errEvidenceTail, err.Error())
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return failWith("invalid_argument",
			"Pass a non-empty symbol name to explore.",
			"name must not be empty")
	}

	minConf, err := parseMinConfidence(args.MinConfidence)
	if err != nil {
		return failFrom(err, "%v", err)
	}

	limit := args.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	q := symbolQuery{
		Tool:       "explore",
		Param:      "name",
		PathParam:  "path",
		LineParam:  "line",
		Name:       name,
		Path:       args.Path,
		Line:       args.Line,
		Prefer:     callableKinds,
		PreferWord: "functions and methods",
		PreferNoun: "function or method",
		// A configuration key is answered for too: its readers are listed below.
		Tolerate: append(append([]string(nil), typeKinds...), configKind),
	}

	sel, sc, scResp := s.selectSymbol(ctx, req, q)
	if sc != nil {
		return sc, scResp, nil
	}
	runID, status, target := sel.RunID, sel.Status, sel.Target

	// 1. Definition excerpt.
	excerpt, symHash, masked, whole := s.wholeSource(ctx, runID, target.SymbolHit)
	if !whole {
		excerpt = s.symbolExcerpt(ctx, runID, target.SymbolHit)
	}

	edgePage := s.deps.Registry.EdgePage
	if s.exploreEdgePageHook != nil {
		edgePage = s.exploreEdgePageHook
	}

	var sectionNotes []string

	// 2. Upstream callers.
	callerFilter := registry.EdgeFilter{MinConfidence: minConf, Kinds: []string{string(model.EdgeCalls)}}
	callerEdges, callerTotal, callerErr := edgePage(ctx, runID, target.ID, true, limit, 0, callerFilter)
	if callerErr != nil {
		sectionNotes = append(sectionNotes, fmt.Sprintf("callers unavailable: %v", callerErr))
	}

	// 3. Downstream callees.
	calleeFilter := registry.EdgeFilter{MinConfidence: minConf, Kinds: []string{string(model.EdgeCalls)}}
	calleeEdges, calleeTotal, calleeErr := edgePage(ctx, runID, target.ID, false, limit, 0, calleeFilter)
	if calleeErr != nil {
		sectionNotes = append(sectionNotes, fmt.Sprintf("callees unavailable: %v", calleeErr))
	}

	// Compute architectural centrality tier (hub, connector, leaf) based on in-degree and call topology.
	centralityTier := "leaf"
	callerCountText := fmt.Sprintf("%d caller(s)", callerTotal)
	inDegText := fmt.Sprintf("%d", callerTotal)
	if callerErr != nil {
		callerCountText = "callers unavailable"
		inDegText = "unavailable"
	}
	calleeCountText := fmt.Sprintf("%d callee(s)", calleeTotal)
	outDegText := fmt.Sprintf("%d", calleeTotal)
	if calleeErr != nil {
		calleeCountText = "callees unavailable"
		outDegText = "unavailable"
	}
	centralityDesc := fmt.Sprintf("Leaf / helper symbol (in-degree: %s, out-degree: %s)", inDegText, outDegText)
	if callerErr == nil && callerTotal >= 15 {
		centralityTier = "hub"
		centralityDesc = fmt.Sprintf("Architectural Hub: high centrality, widely referenced across the codebase (in-degree: %s, out-degree: %s); changes carry high blast-radius", inDegText, outDegText)
	} else if callerErr == nil && callerTotal >= 3 {
		centralityTier = "connector"
		centralityDesc = fmt.Sprintf("Subsystem Connector (in-degree: %s, out-degree: %s)", inDegText, outDegText)
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("Explored %s (%s) [%s] at %s:%d: %s, %s recorded.",
			target.Name, target.Kind, centralityTier, target.FilePath, target.StartLine, callerCountText, calleeCountText),
		Notes: sectionNotes,
	}
	if whole {
		resp.Summary += fmt.Sprintf(" Its excerpt is the whole source, lines %d-%d; symbol_hash: %s.", target.StartLine, target.EndLine, symHash)
		if masked {
			resp.Notes = append(resp.Notes, maskedSourceNote)
		}
	} else if n := target.EndLine - target.StartLine + 1; excerpt != "" && s.limits.MaxExcerptLines > 0 && n > s.limits.MaxExcerptLines {
		hint := ""
		if s.hasTool("definition") {
			hint = " Call 'definition' with whole: true for all of them."
		} else if s.hasTool("graphlume") {
			hint = " " + s.callHint("read_symbol", "for all of them")
		}
		resp.Notes = append(resp.Notes, fmt.Sprintf("Only the opening of its %d lines is shown.%s", n, hint))
	}

	// Attach target definition item first.
	resp.Items = append(resp.Items, Item{
		Kind:       target.Kind,
		Name:       target.Name,
		FQN:        target.FQN,
		Path:       target.FilePath,
		Line:       target.StartLine,
		Confidence: target.Confidence,
		Source:     target.Source,
		Why:        "definition",
		Excerpt:    excerpt,
		whole:      whole,
	})
	// What the source itself says not to break, beside the definition so a
	// bounded answer drops callers before it drops the warning.
	if it, ok := s.markedItem(ctx, runID, target.SymbolHit); ok {
		resp.Items = append(resp.Items, it)
	}

	// Upstream callers.
	for _, e := range callerEdges {
		resp.Items = append(resp.Items, Item{
			Kind:       "caller",
			Name:       sourceName(e),
			Path:       e.EvidenceFile,
			Line:       e.EvidenceLine,
			Confidence: e.Confidence,
			Source:     e.Source,
		})
	}
	if callerErr == nil && callerTotal > len(callerEdges) {
		resp.markTruncated(fmt.Sprintf("showing %d of %d caller(s)", len(callerEdges), callerTotal))
		if hint := s.callHint("callers", fmt.Sprintf("for all %d caller(s) of %s", callerTotal, target.Name)); hint != "" {
			resp.Notes = append(resp.Notes, hint)
		}
	}

	// Calls the inline handlers of routes declared here make: the literal is
	// the route's handler and holds its calls (inlinehandler.go).
	var inlineEndpoints []registry.Endpoint
	endpointsList, endpointsErr := s.endpointReport(ctx, runID)
	if endpointsErr == nil {
		for _, ep := range endpointsList {
			if declaredInlineIn(ep, target.SymbolHit) {
				inlineEndpoints = append(inlineEndpoints, ep)
			}
		}
	}
	inlineCallees, inlineTotal, inlineErr := s.inlineCalleeItems(ctx, runID, inlineEndpoints, &target.SymbolHit, minConf, limit)
	if inlineErr != nil {
		resp.Notes = append(resp.Notes, fmt.Sprintf("inline handler callees unavailable: %v", inlineErr))
	}

	// Downstream callees.
	for _, e := range calleeEdges {
		resp.Items = append(resp.Items, Item{
			Kind:       "callee",
			Name:       cmp.Or(e.DstQualified, e.DstName),
			Path:       e.EvidenceFile,
			Line:       e.EvidenceLine,
			Confidence: e.Confidence,
			Source:     e.Source,
		})
	}
	resp.Items = append(resp.Items, inlineCallees...)
	if inlineTotal > 0 {
		resp.Summary = strings.TrimSuffix(resp.Summary, " recorded.") + fmt.Sprintf(
			" recorded, and %d more in the inline handlers of the routes it declares.", inlineTotal)
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d further call(s) are made by the inline handlers of %d route(s) %s declares; each is the route's handler, so the calls are recorded from it (listed as callee rows naming the route).",
			inlineTotal, len(inlineEndpoints), target.Name))
		if inlineTotal > len(inlineCallees) {
			resp.markTruncated(fmt.Sprintf("showing %d of %d inline handler call(s)", len(inlineCallees), inlineTotal))
		}
	}
	if calleeErr == nil && calleeTotal > len(calleeEdges) {
		resp.markTruncated(fmt.Sprintf("showing %d of %d callee(s)", len(calleeEdges), calleeTotal))
		if hint := s.callHint("callees", fmt.Sprintf("for all %d callee(s) of %s", calleeTotal, target.Name)); hint != "" {
			resp.Notes = append(resp.Notes, hint)
		}
	}

	// 4. Impact / blast-radius summary if graph is present.
	if s.deps.Graph != nil {
		impactMinConf := minConf
		if strings.TrimSpace(args.MinConfidence) == "" {
			impactMinConf = impact.DefaultMinConfidence
		}
		rep, err := impact.AnalyzeTarget(ctx, s.capDeps, runID, capability.TargetFromCandidate(target.Name, target),
			impact.Options{MinConfidence: impactMinConf, HubDegreeLimit: 0, CheckValueUse: false})
		if err != nil {
			resp.Notes = append(resp.Notes, fmt.Sprintf("impact unavailable: %v", err))
		} else {
			_, reach := impactItems(rep)
			resp.Items = append(resp.Items, Item{
				Kind: "impact",
				Name: reach.summary(),
				Path: target.FilePath,
				Line: target.StartLine,
				Why:  "transitive impact",
			})
		}
	}

	// 5. The routes this definition serves. A route is declared where the
	// framework is told about it, usually not where the handler is, so the
	// edge from the route is what says so; the file and line only identify a
	// route declared inside the definition itself (an inline handler).
	served, handled := 0, 0
	if err := endpointsErr; err != nil {
		resp.Notes = append(resp.Notes, fmt.Sprintf("endpoints unavailable: %v", err))
	} else {
		for _, ep := range endpointsList {
			inline := ep.HandlerID == 0 && ep.FilePath == target.FilePath && ep.Line >= target.StartLine && ep.Line <= target.EndLine
			literal := declaredInlineIn(ep, target.SymbolHit)
			if ep.HandlerID != target.ID && !inline && !literal {
				continue
			}
			served++
			if !literal {
				handled++
			}
			if served > limit {
				continue
			}
			why := fmt.Sprintf("HTTP endpoint handled by %s", target.Name)
			if literal {
				why = fmt.Sprintf("HTTP endpoint declared in %s, handled by its %s", target.Name, ep.Handler)
			}
			resp.Items = append(resp.Items, Item{
				Kind: "endpoint",
				Name: ep.Signature,
				Path: ep.FilePath,
				Line: ep.Line,
				Why:  why,
			})
		}
	}

	// A configuration key has readers, not callers: the sites that read it,
	// bound to any of its declarations. Listed here so the default profile,
	// which has no config tool, answers "who reads KEY" through explore.
	configReaders := 0
	if target.Kind == string(model.KindConfiguration) {
		rows, err := s.deps.Registry.ConfigReaders(ctx, runID, target.Name, limit+1)
		if err != nil {
			resp.Notes = append(resp.Notes, fmt.Sprintf("config readers unavailable: %v", err))
		}
		configReaders = len(rows)
		for i, rd := range rows {
			if i >= limit {
				resp.Notes = append(resp.Notes, fmt.Sprintf(
					"More than %d site(s) read %s; the config tool lists them all.", limit, target.Name))
				break
			}
			resp.Items = append(resp.Items, Item{
				Kind: "config_reader", Name: rd.Symbol, Path: rd.FilePath, Line: rd.Line,
				Confidence: string(rd.Confidence),
				Why:        "reads " + rd.Key + " via " + strings.TrimSuffix(rd.Mechanism, " derived"),
			})
		}
	}

	// Covering tests, so "understand this symbol" is one call rather than
	// explore + tests. Bounded (depth 3, five rows): explore is a
	// summary, and tests is the full answer with its coverage caveats.
	if rep, terr := tests.FindTestsForTarget(ctx, s.capDeps, runID,
		capability.TargetFromCandidate(target.Name, target), tests.Options{MaxDepth: 3}); terr != nil {
		resp.Notes = append(resp.Notes, fmt.Sprintf("tests unavailable: %v", terr))
	} else {
		runnable, _, _ := splitRunnable(rep.Tests)
		for i, t := range runnable {
			if i >= exploreMaxTests {
				resp.Notes = append(resp.Notes, fmt.Sprintf(
					"%d more test(s) reach %s; tests lists them all.", len(runnable)-exploreMaxTests, target.Name))
				break
			}
			resp.Items = append(resp.Items, Item{
				Kind: "test", Name: t.Name, Path: t.FilePath,
				Confidence: string(t.Confidence),
				Why:        fmt.Sprintf("found by %s", t.Strongest),
			})
		}
		if len(runnable) == 0 {
			resp.Notes = append(resp.Notes, fmt.Sprintf(
				"No test was found reaching %s within 3 calls; tests says whether that is a real absence.", target.Name))
		}
	}

	// Apply coverage gate.
	s.gate(ctx, resp, sel, "explore", aboutCallers)

	resp.Notes = append(resp.Notes, fmt.Sprintf("Centrality: %s.", centralityDesc))

	if callerTotal == 0 && handled > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"No code calls %s: %d route(s) serve it. The framework calls a handler, so its callers are the routes listed, not call edges.",
			target.Name, handled))
	} else if callerTotal == 0 && configReaders > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%s is a configuration key: code reads it rather than calls it, so its readers are the config_reader rows, not call edges.",
			target.Name))
	} else if callerTotal == 0 {
		resp.Notes = append(resp.Notes,
			"No callers found in index. Note that an empty caller result is ambiguous: unindexed callers, dynamic dispatch, or reflection may exist.")
	}
	resp.Items = append(resp.Items, s.docItems(ctx, runID, target.SymbolHit, model.ConfidenceMedium)...)

	resp.groupSites = true
	return s.replyDeduped(ctx, req, resp, args.freshArg)
}

// exploreMaxTests bounds the covering tests explore lists.
const exploreMaxTests = 5
