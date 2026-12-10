package mcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/security"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type taskScopeArgs struct {
	Task     string `json:"task" jsonschema:"The change you are about to make, in plain English, e.g. 'add retry to the payment callback'. It is parsed the way context parses a task."`
	MaxFiles int    `json:"max_files,omitempty" jsonschema:"Most entry files to list, 1 to 50. Default 10."`
}

// Scope bounds.
const (
	scopeDefaultFiles = 10
	scopeMaxFiles     = 50
	// scopeTestTargets is how many of the most relevant definitions have
	// their tests looked up: each lookup is a graph walk.
	scopeTestTargets = 5
	// scopeMaxTests bounds the tests listed.
	scopeMaxTests = 10
)

func (s *Server) registerTaskScope(allowed map[string]bool) {
	if s.deps.Graph == nil {
		return
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "scope",
		Description: toolDescriptions()["scope"],
	}, s.runTaskScope)
}

// scopeTest is one recommended test with the evidence that found it.
type scopeTest struct {
	hit tests.TestHit
	of  string
}

// runTaskScope is a brief before coding: the files to start in, the tests
// to run, the files not to read and the hotspots among the entry files.
//
// It reads the task the way context does (the same parser, stopwords and
// graph walk, through the same assembled pack), so the two never disagree on
// what a task is about, and it asks the tests capability for tests rather
// than guessing *_test file names.
func (s *Server) runTaskScope(ctx context.Context, call *sdk.CallToolRequest, args taskScopeArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Task) == "" {
		return failWith("invalid_argument", "Pass a task description to scope.", "task must not be empty")
	}
	maxFiles := args.MaxFiles
	switch {
	case maxFiles == 0:
		maxFiles = scopeDefaultFiles
	case maxFiles < 1 || maxFiles > scopeMaxFiles:
		return failWith("invalid_argument", fmt.Sprintf("Pass max_files from 1 to %d, or omit it.", scopeMaxFiles),
			"max_files %d is out of range", maxFiles)
	}

	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, call, err)
	}

	req := devctx.Request{Task: args.Task, Budget: devctx.DefaultBudget(), Semantic: s.deps.PackSemantic,
		Observed: s.observed(ctx, runID)}
	key := ""
	if fp, ferr := s.deps.Registry.CatalogueFingerprint(ctx, runID); ferr == nil {
		key = fmt.Sprintf("%d|%v|%q|%+v|semantic=%t|observed=%s", runID, fp, args.Task, req.Budget, req.Semantic != nil, observedKey(req.Observed))
	}
	pack, err := s.packs.get(key, func() (devctx.Pack, error) {
		return s.assembler.Assemble(ctx, s.deps.Registry, s.deps.Graph, runID, req)
	})
	if err != nil {
		return failFrom(err, "assemble the task's context: %v", err)
	}

	resp := &Response{IndexRevision: runID, IndexStatus: status}
	if pack.Interpretation != "" {
		resp.Notes = append(resp.Notes, "Understood as: "+pack.Interpretation)
	}

	// Entry files in the pack's relevance order, each with its most
	// relevant item. Tests and secret-bearing files are not entry points.
	var entries []devctx.Item
	seen := map[string]bool{}
	var targets []devctx.Item
	for _, it := range pack.Items {
		if it.Kind == "test" || capability.IsTestPath(it.Path) || security.IsSecretBearingPath(it.Path) {
			continue
		}
		if it.FQN != "" && len(targets) < scopeTestTargets {
			targets = append(targets, it)
		}
		if seen[it.Path] || len(entries) >= maxFiles {
			continue
		}
		seen[it.Path] = true
		entries = append(entries, it)
	}

	found, failures := s.scopeTests(ctx, runID, targets)

	paths := make([]string, 0, len(entries))
	for _, e := range entries {
		paths = append(paths, e.Path)
		resp.Items = append(resp.Items, Item{
			Kind: "file", Name: e.Name, Path: e.Path, Line: e.Line, Confidence: e.Confidence,
			Why: "entry file: " + e.Why,
		})
	}
	for _, t := range found {
		resp.Items = append(resp.Items, Item{
			Kind: "test", Name: t.hit.Name, Path: t.hit.FilePath,
			Confidence: string(t.hit.Confidence),
			Why:        fmt.Sprintf("tests %s (%s)", t.of, t.hit.Strongest),
		})
	}

	if dnr, total, derr := s.doNotRead(ctx, runID, paths); derr != nil {
		resp.Notes = append(resp.Notes, "do_not_read is unresolved: "+derr.Error())
	} else {
		adv, _, note := s.hotspotAdvisories(ctx, runID, paths, 0)
		if note != "" {
			resp.Notes = append(resp.Notes, note)
		}
		resp.Stable = newStableContext(dnr, total, adv)
	}

	switch {
	case len(entries) == 0:
		resp.Notes = append(resp.Notes, "Nothing matched: the task names code that is not in this repository, "+
			"or the index did not bind the relationships that lead to it. Unresolved, not absent.")
	case len(found) == 0 && len(failures) == 0:
		resp.Notes = append(resp.Notes, "No test was found for the entry points' definitions: unresolved, "+
			"not absent. The index may not bind the calls that reach them.")
	}
	for i, f := range failures {
		if i == 3 {
			resp.Notes = append(resp.Notes, fmt.Sprintf("%d more test lookups failed.", len(failures)-3))
			break
		}
		resp.Notes = append(resp.Notes, "Test lookup failed, so this is unresolved: "+f+".")
	}

	resp.Summary = fmt.Sprintf("Scope for %q: %d entry file(s), %d test(s) to run, %d file(s) not to read.",
		args.Task, len(entries), len(found), stableTotal(resp.Stable))
	cov := s.coverageFor(ctx, runID, "", "", capability.TargetBinding{}, aboutContext)
	s.applyCoverage(resp, cov, "scoping")
	return s.reply(ctx, call, resp)
}

// scopeTests asks the tests capability for the tests of each target and
// merges them strongest evidence first: a test reached by a proven call
// outranks one matched by its file name, whichever target it came from. Ties
// keep the targets' relevance order.
func (s *Server) scopeTests(ctx context.Context, runID int64, targets []devctx.Item) ([]scopeTest, []string) {
	var out []scopeTest
	var failures []string
	seen := map[string]bool{}
	for _, it := range targets {
		tgt, err := capability.ResolveTarget(ctx, s.capDeps, runID, it.FQN)
		if err != nil {
			var amb *capability.AmbiguousTargetError
			if !errors.As(err, &amb) && !errors.Is(err, capability.ErrTargetNotFound) {
				failures = append(failures, fmt.Sprintf("tests of %s: %v", it.Name, err))
			}
			continue
		}
		rep, err := tests.FindTestsForTarget(ctx, s.capDeps, runID, tgt, tests.Options{})
		if err != nil {
			failures = append(failures, fmt.Sprintf("tests of %s: %v", it.Name, err))
			continue
		}
		for _, h := range rep.Tests {
			if !h.Runnable {
				continue
			}
			k := h.FilePath + "|" + h.Name
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, scopeTest{hit: h, of: it.Name})
		}
	}
	rankTests(out)
	if len(out) > scopeMaxTests {
		out = out[:scopeMaxTests]
	}
	return out, failures
}

// rankTests orders tests found for several targets strongest evidence
// first, as the tests capability orders one target's: the stronger signal's
// confidence, then the shorter proven call path. Stable, so ties keep the
// order the targets were asked in.
func rankTests(ts []scopeTest) {
	sort.SliceStable(ts, func(i, j int) bool {
		a, b := ts[i].hit, ts[j].hit
		if a.Confidence.Rank() != b.Confidence.Rank() {
			return a.Confidence.Rank() > b.Confidence.Rank()
		}
		return depthKey(a.Depth) < depthKey(b.Depth)
	})
}

// depthKey orders call depths with zero, no call path, last.
func depthKey(d int) int {
	if d <= 0 {
		return int(^uint(0) >> 1)
	}
	return d
}

func stableTotal(sc *StableContext) int {
	if sc == nil {
		return 0
	}
	return sc.DoNotReadTotal
}
