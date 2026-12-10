package mcp

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/pdg"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The gates and flows_to actions answer from the program dependence graph of
// the one function holding a line: gates lists the conditions that decide
// whether the line runs (control dependence), flows_to the assignments whose
// values may reach what the line reads (reaching definitions). The graph is
// built from the index's copy of the file when asked; `index --pdg` turns the
// actions on and records the functions it skipped. Both read and write
// nothing else.

type pdgArgs struct {
	Path  string
	Line  int
	Name  string // flows_to: the variable; empty for every one the line reads
	Limit int
}

// pdgOff is the answer when the index was built without --pdg.
const pdgOff = "The program dependence graph is off for this index (it is off by default). " +
	"Run `graphlume index --pdg` to build it, then ask again."

// pdgConfidence is the confidence of every PDG answer: statement-level, local
// variables only, exceptions approximated.
const pdgConfidence = "medium"

// pdgFunction finds and builds the function holding args.Line. A nil Func
// with a non-nil Response is an answer to return as it stands.
func (s *Server) pdgFunction(ctx context.Context, req *sdk.CallToolRequest, args pdgArgs, action string) (*pdg.Func, *Response, *sdk.CallToolResult, error) {
	if strings.TrimSpace(args.Path) == "" || args.Line <= 0 {
		res, _, err := failWith("invalid_argument",
			fmt.Sprintf("Pass path (a file relative to the repository root) and line (1-based) for '%s'.", action),
			"%s needs path and line", action)
		return nil, nil, res, err
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		res, _, err := s.noRun(ctx, req, err)
		return nil, nil, res, err
	}
	resp := &Response{IndexRevision: runID, IndexStatus: status}
	rec, ok := pdg.Load(s.deps.MetaDir)
	if !ok {
		resp.Summary = pdgOff
		return nil, resp, nil, nil
	}
	if rec.Run != runID {
		resp.Notes = append(resp.Notes, fmt.Sprintf("`index --pdg` last ran on index revision %d; this answer is built from revision %d, so its skipped-function count may be stale.", rec.Run, runID))
	}
	p := path.Clean(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(args.Path)), "./"))
	f, err := s.deps.Registry.FileByPath(ctx, runID, p)
	if errors.Is(err, registry.ErrNotFound) {
		resp.Summary = "No indexed file has this path. That is not proof it does not exist; pass a path relative to the repository root."
		return nil, resp, nil, nil
	}
	if err != nil {
		res, _, err := failFrom(err, "%s: %v", action, err)
		return nil, nil, res, err
	}
	if !pdg.Supported(f.Language) {
		resp.Summary = fmt.Sprintf("The program dependence graph reads Go, TypeScript, JavaScript, Python and Java; this file is indexed as %s.", f.Language)
		return nil, resp, nil, nil
	}
	text, ok, err := s.deps.Registry.FileText(ctx, runID, p)
	if err != nil {
		res, _, err := failFrom(err, "%s: %v", action, err)
		return nil, nil, res, err
	}
	if !ok {
		resp.Reliability = &Reliability{Level: ReliabilityNone,
			Lead: "The index holds no text for this file (skipped as too large or binary, or redacted), so its graph cannot be built."}
		return nil, resp, nil, nil
	}
	file, err := pdg.Analyze(ctx, f.Language, []byte(text), pdg.Options{Budget: rec.Budget})
	if err != nil {
		if errors.Is(err, pdg.ErrTooLarge) {
			resp.Reliability = &Reliability{Level: ReliabilityNone, Lead: "The file is too large to analyse, so no graph is built for it."}
			return nil, resp, nil, nil
		}
		res, _, err := failFrom(err, "%s: %v", action, err)
		return nil, nil, res, err
	}
	fn := file.FuncAt(args.Line)
	if fn == nil {
		resp.Summary = fmt.Sprintf("Line %d is not inside a function the graph covers.", args.Line)
		return nil, resp, nil, nil
	}
	if fn.Skipped {
		resp.Reliability = &Reliability{Level: ReliabilityNone,
			Lead: fmt.Sprintf("The function holding line %d is past the per-function budget and was skipped whole (%s); no partial graph is answered.", args.Line, pdg.SkippedMark)}
		resp.Items = append(resp.Items, Item{Kind: pdg.SkippedMark, Name: fn.Name, Path: p, Line: fn.Line, Why: fn.SkipReason})
		return nil, resp, nil, nil
	}
	resp.Notes = append(resp.Notes,
		"Built per statement from the parse tree: && and || do not split a statement, a labelled break or continue is taken to name the innermost loop, an exception is taken to leave a try body only at its start or end, and fields, globals and calls are not definitions.")
	return fn, resp, nil, nil
}

func (s *Server) gatesAction(ctx context.Context, req *sdk.CallToolRequest, args pdgArgs) (*sdk.CallToolResult, *Response, error) {
	fn, resp, res, err := s.pdgFunction(ctx, req, args, "gates")
	if res != nil || err != nil {
		return res, nil, err
	}
	if fn == nil {
		return s.reply(ctx, req, resp)
	}
	p := filepath.ToSlash(args.Path)
	gates := fn.Gates(args.Line)
	limit := args.Limit
	if limit <= 0 || limit > s.limits.MaxItems {
		limit = s.limits.MaxItems
	}
	for i, g := range gates {
		if i == limit {
			resp.markTruncated(fmt.Sprintf("showing %d of %d gates", limit, len(gates)))
			break
		}
		resp.Items = append(resp.Items, Item{
			Kind: "gate", Name: fn.Name, Path: p, Line: g.Line, Confidence: pdgConfidence,
			Why:     fmt.Sprintf("decides line %d; %d level(s) up", args.Line, g.Depth),
			Excerpt: g.Text + "\n(branch taken: " + g.Branch + ")",
		})
	}
	resp.Summary = fmt.Sprintf("%d condition(s) decide whether line %d of %s runs, the nearest first.", len(gates), args.Line, fn.Name)
	if len(gates) == 0 {
		resp.Summary = fmt.Sprintf("No condition in %s decides whether line %d runs: it runs whenever the function reaches it, or no statement starts there.", fn.Name, args.Line)
	}
	return s.reply(ctx, req, resp)
}

func (s *Server) flowsToAction(ctx context.Context, req *sdk.CallToolRequest, args pdgArgs) (*sdk.CallToolResult, *Response, error) {
	fn, resp, res, err := s.pdgFunction(ctx, req, args, "flows_to")
	if res != nil || err != nil {
		return res, nil, err
	}
	if fn == nil {
		return s.reply(ctx, req, resp)
	}
	p := filepath.ToSlash(args.Path)
	v := strings.TrimSpace(args.Name)
	defs := fn.ReachingDefs(args.Line, v)
	limit := args.Limit
	if limit <= 0 || limit > s.limits.MaxItems {
		limit = s.limits.MaxItems
	}
	for i, d := range defs {
		if i == limit {
			resp.markTruncated(fmt.Sprintf("showing %d of %d definitions", limit, len(defs)))
			break
		}
		resp.Items = append(resp.Items, Item{
			Kind: "definition", Name: d.Var, Path: p, Line: d.Line, Confidence: pdgConfidence,
			Why:     fmt.Sprintf("may reach line %d", args.Line),
			Excerpt: d.Text,
		})
	}
	what := "what line %d reads"
	if v != "" {
		what = "the value of the named variable at line %d"
	}
	resp.Summary = fmt.Sprintf("%d definition(s) in %s may flow to "+what+".", len(defs), fn.Name, args.Line)
	if len(defs) == 0 {
		resp.Summary = fmt.Sprintf("No local definition in %s flows to "+what+": it reads none, or only fields, globals or names defined elsewhere.", fn.Name, args.Line)
	}
	return s.reply(ctx, req, resp)
}

// pdgNoteFiles bounds the files one taint answer builds graphs for.
const pdgNoteFiles = 50

// pdgGatesNote names the conditions guarding a line, for taint's paths; empty
// when the graph says nothing about the line. The caller checks the graph is
// on (index --pdg); cache holds the files already built.
func (s *Server) pdgGatesNote(ctx context.Context, runID int64, file string, line int, cache map[string]*pdg.File) string {
	if line <= 0 {
		return ""
	}
	pf, seen := cache[file]
	if !seen {
		if len(cache) >= pdgNoteFiles {
			return ""
		}
		cache[file] = nil
		f, err := s.deps.Registry.FileByPath(ctx, runID, file)
		if err != nil || !pdg.Supported(f.Language) {
			return ""
		}
		text, ok, err := s.deps.Registry.FileText(ctx, runID, file)
		if err != nil || !ok {
			return ""
		}
		if pf, err = pdg.Analyze(ctx, f.Language, []byte(text), pdg.Options{}); err != nil {
			return ""
		}
		cache[file] = pf
	}
	if pf == nil {
		return ""
	}
	fn := pf.FuncAt(line)
	if fn == nil {
		return ""
	}
	if fn.Skipped {
		return fmt.Sprintf("%s:%d %s", file, line, pdg.SkippedMark)
	}
	gates := fn.Gates(line)
	if len(gates) == 0 {
		return ""
	}
	lines := make([]string, 0, len(gates))
	for _, g := range gates {
		lines = append(lines, fmt.Sprintf("%d (%s)", g.Line, branchWord(g.Branch)))
	}
	return fmt.Sprintf("%s:%d runs only when the conditions at line(s) %s take those branches", file, line, strings.Join(lines, ", "))
}

// branchWord is a branch label fit for metadata: a case's own text is
// repository content, so it is named only as "a case".
func branchWord(label string) string {
	switch label {
	case "true", "false", "default", "no case", "":
		return label
	}
	return "a case"
}
