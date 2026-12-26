package mcp

import (
	stdctx "context"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/capability/planchange"
	"github.com/sutrakam/graphlume/internal/capability/tests"
)

// impactModeDryRun is the impact mode that checks a planned edit.
const impactModeDryRun = "dry_run"

// impactDryRun answers impact in dry_run mode: what an edit to the planned
// symbols and files reaches, before it is made. A planned target the index
// does not hold is an item saying so, not an error.
func (s *Server) impactDryRun(ctx stdctx.Context, req *sdk.CallToolRequest, args impactArgs) (*sdk.CallToolResult, *Response, error) {
	if args.Enumerate || args.MinConfidence != "" || args.HubDegreeLimit != 0 || args.Path != "" || args.Line != 0 {
		return failWith("invalid_argument",
			"In dry_run mode pass planned_symbols and planned_files only (symbol counts as one more planned symbol).",
			"dry_run takes no enumerate, min_confidence, hub_degree_limit, path or line")
	}
	symbols := append([]string(nil), args.PlannedSymbols...)
	if strings.TrimSpace(args.Symbol) != "" {
		symbols = append(symbols, args.Symbol)
	}
	page, err := s.page(args.pageArg, "dry-run row(s)")
	if err != nil {
		return pageFailure(err)
	}
	siblings := s.startSiblingCheck(ctx)
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	edits := siblings()

	rep, err := planchange.PlanEdit(ctx, s.capDeps, runID, planchange.DryRunRequest{
		Symbols:   symbols,
		Files:     args.PlannedFiles,
		Data:      s.deps.Registry,
		Policy:    s.deps.Config.Policy,
		Siblings:  edits,
		Workspace: tests.RootWorkspace(s.deps.Config.RepoRoot),
	})
	switch {
	case errors.Is(err, planchange.ErrPlannedTargets):
		return failEcho("invalid_argument",
			fmt.Sprintf("Pass at least one of planned_symbols and planned_files, at most %d of each.", planchange.MaxDryRunTargets),
			"the planned targets are missing or too many"+errEvidenceTail, err.Error())
	case err != nil:
		return failFrom(err, "dry run: %v", err)
	}

	var items []Item
	for _, m := range rep.Missing {
		items = append(items, Item{Kind: "not_in_index", Name: m.Target, Why: m.Kind + ": " + m.Reason})
	}
	for _, a := range rep.Ambiguous {
		items = append(items, Item{Kind: "ambiguous", Name: a.Target,
			Why: "several definitions share this name; plan one of: " + strings.Join(a.Candidates, "; ")})
	}
	callers := 0
	for _, ps := range rep.Symbols {
		for _, c := range ps.Callers {
			callers++
			items = append(items, Item{Kind: "caller", Name: c.Caller.Name, FQN: c.Caller.FQN, Path: c.File, Line: c.Line,
				Confidence: string(c.Confidence), Why: fmt.Sprintf("%s calls planned %s (%s)", c.Caller.Name, ps.Target.Name, c.Via)})
		}
	}
	for _, c := range rep.Contracts {
		items = append(items, Item{Kind: "route", Name: c.Route, Path: c.Path, Line: c.Line,
			Why: fmt.Sprintf("planned %s %s this route", c.Symbol, c.Role)})
	}
	for _, t := range rep.Tables {
		items = append(items, Item{Kind: "table", Name: t.Name, Path: t.Path, Line: t.Line, Why: t.Access + " in the planned code"})
	}
	for _, k := range rep.ConfigKeys {
		items = append(items, Item{Kind: "config_key", Name: k.Name, Path: k.Path, Line: k.Line,
			Why: "read in the planned code (" + k.Access + "); the value is never read"})
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("Dry run of %d planned symbol(s) in %d planned file(s): %d proven or high caller(s) to update, %d route(s), %d table access(es), %d configuration read(s); %d planned target(s) %s.",
			len(rep.Symbols), len(rep.Files), callers, len(rep.Contracts), len(rep.Tables), len(rep.ConfigKeys),
			len(rep.Missing), planchange.NotInIndex),
	}
	paginate(resp, page, items)
	for _, ps := range rep.Symbols {
		if ps.BelowHigh > 0 {
			resp.Notes = append(resp.Notes, fmt.Sprintf(
				"%s has %d more direct site(s) at medium or low; impact with enumerate lists them.", ps.Target.Name, ps.BelowHigh))
		}
		if ps.Unlisted > 0 {
			resp.Notes = append(resp.Notes, fmt.Sprintf(
				"%s: %d reference(s) spelled like it are bound to nothing, so no caller list carries them.", ps.Target.Name, ps.Unlisted))
		}
	}
	for _, l := range rep.PolicyRules {
		resp.Notes = append(resp.Notes, "Policy governing the planned files: "+l.Line)
	}
	applySiblingAdvisory(resp, edits, rep.Files)
	s.noteLocks(ctx, resp, rep.Files)
	resp.Notes = append(resp.Notes, s.runNotes(rep.TestPlan, false)...)
	resp.Notes = append(resp.Notes, rep.Unknowns...)
	return s.reply(ctx, req, resp)
}
