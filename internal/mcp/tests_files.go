package mcp

import (
	stdctx "context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/tests"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxTestsFileSymbols bounds how many symbols one files/changed call walks
// from; the answer says when it stopped.
const maxTestsFileSymbols = 300

// findTestsForFiles answers tests for files=[...] or changed=WORKTREE: the
// tests that reach any symbol defined in those files, each listed once, the
// strongest evidence first.
func (s *Server) findTestsForFiles(ctx stdctx.Context, req *sdk.CallToolRequest, args testsArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Symbol) != "" {
		return failWith("invalid_argument",
			"Pass either symbol, or files / changed, not both.",
			"symbol and files/changed were both given")
	}
	minConf, err := parseMinConfidence(args.MinConfidence)
	if err != nil {
		return failFrom(err, "%v", err)
	}
	if err := parseHubDegreeLimit(args.HubDegreeLimit); err != nil {
		return failFrom(err, "%v", err)
	}
	if args.MaxDepth < 0 || args.MaxDepth > 8 {
		return failWith("invalid_argument", "Pass max_depth between 1 and 8, or omit it.",
			"max_depth %d is out of range", args.MaxDepth)
	}
	page, err := s.page(args.pageArg, "test(s)")
	if err != nil {
		return pageFailure(err)
	}

	root := s.deps.Config.RepoRoot
	files := make([]string, 0, len(args.Files))
	for _, f := range args.Files {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		if filepath.IsAbs(f) {
			if rel, rerr := filepath.Rel(root, f); rerr == nil && !strings.HasPrefix(rel, "..") {
				f = rel
			}
		}
		files = append(files, filepath.ToSlash(filepath.Clean(f)))
	}
	var notes []string
	if args.Changed != "" {
		if args.Changed != "WORKTREE" {
			return failWith("invalid_argument",
				"Pass changed=WORKTREE, or list the files in files.",
				"changed %q is not supported; only WORKTREE is", args.Changed)
		}
		rctx, cancel := stdctx.WithTimeout(ctx, groundingTreeReadLimit)
		changed, rerr := s.worktree.read(rctx, root)
		cancel()
		if rerr != nil {
			return failFrom(rerr, "could not read the working tree's changes: %v", rerr)
		}
		files = append(files, changed...)
		if len(changed) == 0 && len(args.Files) == 0 {
			notes = append(notes, "git reports no changed tracked file in the working tree (untracked files are not listed).")
		}
	}
	sort.Strings(files)
	files = dedupSorted(files)

	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return failFrom(err, "%v", err)
	}
	syms, _, err := s.deps.Registry.SymbolsOfFiles(ctx, runID, files)
	if err != nil {
		return failFrom(err, "symbols of the files: %v", err)
	}
	truncated := len(syms) > maxTestsFileSymbols
	if truncated {
		syms = syms[:maxTestsFileSymbols]
	}
	pathOf := map[int64]string{}
	if len(syms) > 0 {
		_, pathOf, _ = s.deps.Registry.SymbolsOfFiles(ctx, runID, files)
	}

	best := map[string]tests.TestHit{}
	var order []string
	reached := 0
	var unfinished, unread []string
	for _, sy := range syms {
		tgt := capability.Target{
			Query: sy.Name, SymbolID: sy.ID, Name: sy.Name, FQN: sy.FQN, Kind: string(sy.Kind),
			FilePath: pathOf[sy.ID], Line: sy.Range.Start.Line,
		}
		rep, ferr := tests.FindTestsForTarget(ctx, s.capDeps, runID, tgt, tests.Options{
			MinConfidence: minConf, MaxDepth: args.MaxDepth, HubDegreeLimit: args.HubDegreeLimit, CheckValueUse: true,
		})
		if ferr != nil {
			return failFrom(ferr, "test discovery for %s: %v", sy.Name, ferr)
		}
		runnable, _, _ := splitRunnable(rep.Tests)
		if len(runnable) > 0 {
			reached++
		} else if rep.ValueUse.Unfinished() {
			unfinished = append(unfinished, sy.Name)
		} else if !rep.ValueUse.Settled() && !rep.ValueUse.Any() {
			unread = append(unread, sy.Name)
		}
		for _, h := range runnable {
			k := symbolKey(h.Symbol)
			if old, ok := best[k]; !ok {
				best[k] = h
				order = append(order, k)
			} else if betterHit(h, old) {
				best[k] = h
			}
		}
	}
	hits := make([]tests.TestHit, 0, len(order))
	for _, k := range order {
		hits = append(hits, best[k])
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if betterHit(hits[i], hits[j]) != betterHit(hits[j], hits[i]) {
			return betterHit(hits[i], hits[j])
		}
		return hits[i].Name < hits[j].Name
	})

	resp := &Response{IndexRevision: runID, IndexStatus: status}
	resp.Summary = fmt.Sprintf("%d test(s) reach the %d symbol(s) defined in %d file(s); %d of those symbol(s) have a test.",
		len(hits), len(syms), len(files), reached)
	if n := len(unfinished); n > 0 {
		resp.Summary += fmt.Sprintf(" Whether a test reaches %d of the others is NOT KNOWN: the search for uses of them that "+
			"are not recorded as calls stopped at its time limit (%s).", n, firstNames(unfinished, 3))
	}
	if n := len(unread); n > 0 {
		resp.Summary += fmt.Sprintf(" Whether a test reaches %d of the others is NOT KNOWN: a name was not checked for uses that "+
			"are not recorded as calls (%s).", n, firstNames(unread, 3))
	}
	resp.Notes = append(resp.Notes, notes...)
	if len(syms) == 0 {
		resp.Notes = append(resp.Notes, "The index holds no symbol for these files: they may be new, excluded or not indexed yet. "+
			"This says nothing about whether they are tested.")
	} else if reached < len(syms) {
		resp.Notes = append(resp.Notes, fmt.Sprintf("%d symbol(s) in these files have no test found; call tests with a symbol "+
			"for the reason, as the index may not see a test that reaches one.", len(syms)-reached))
	}
	items := make([]Item, 0, len(hits))
	for _, t := range hits {
		var sigs []string
		for _, sg := range t.Signals {
			sigs = append(sigs, string(sg.Signal))
		}
		why := "found by " + strings.Join(sigs, ", ")
		switch {
		case t.Depth == 1:
			why = "calls a symbol in the files directly; " + why
		case t.Depth > 1:
			why = fmt.Sprintf("reaches one through %d calls; %s", t.Depth, why)
		}
		items = append(items, Item{Kind: "test", Name: t.Name, Path: t.FilePath, Confidence: string(t.Confidence), Why: why})
	}
	paginate(resp, page, items)
	plan := tests.MinimalCommands(hits, tests.RootWorkspace(root))
	resp.TestPlan = &plan
	resp.Notes = append(resp.Notes, s.runNotes(plan, true)...)
	if truncated {
		resp.markTruncated(fmt.Sprintf("only the first %d symbols of the files were walked", maxTestsFileSymbols))
	}
	return s.reply(ctx, req, resp)
}

// firstNames is the first n names and how many more there are.
func firstNames(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:n], ", "), len(names)-n)
}

// betterHit reports whether a is stronger evidence than b: higher confidence,
// then the shorter proven call path (no path last).
func betterHit(a, b tests.TestHit) bool {
	if a.Confidence.Rank() != b.Confidence.Rank() {
		return a.Confidence.Rank() > b.Confidence.Rank()
	}
	return depthKey(a.Depth) < depthKey(b.Depth)
}

func dedupSorted(s []string) []string {
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}
