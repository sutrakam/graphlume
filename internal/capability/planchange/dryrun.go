package planchange

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// # Pre-edit dry run
//
// Before an agent edits, it can name what it plans to touch, symbols and
// files, and ask what that edit reaches: the proven and high callers to
// update, the routes it serves or calls, the tables and configuration keys
// it touches, the policy rules that govern the files, the sibling worktrees
// already editing them, and the smallest test command that covers it. One
// answer instead of a round of callers, tests, db and config calls.
//
// A planned target the index does not hold is reported as NotInIndex, never
// as a mistake: the index is a snapshot, and the symbol may be new, its file
// excluded, or its name misspelled. Empty means unresolved, not absent.

// NotInIndex is the reason given for a planned target the index lacks.
const NotInIndex = "not in index (new, excluded, or misspelled)"

// MaxDryRunTargets bounds the planned symbols and files one dry run takes,
// each.
const MaxDryRunTargets = 50

// ErrPlannedTargets is returned for a dry run with no planned target, or
// more than MaxDryRunTargets symbols or files.
var ErrPlannedTargets = fmt.Errorf("planchange: a dry run takes at least one planned symbol or file, and at most %d of each", MaxDryRunTargets)

// DryRunData is the registry surface a dry run reads beyond Deps.
type DryRunData interface {
	DataTouchedBy(ctx context.Context, runID int64, symbolIDs []int64, paths []string) (tables, keys []registry.DataTouch, err error)
	FileByPath(ctx context.Context, runID int64, path string) (*model.File, error)
	EndpointReport(ctx context.Context, runID int64) ([]registry.Endpoint, error)
}

var _ DryRunData = (*registry.Registry)(nil)

// DryRunRequest is what the caller plans to edit, and what to check it against.
type DryRunRequest struct {
	Symbols []string
	Files   []string

	Data      DryRunData
	Policy    policy.Policy
	Siblings  acquiregit.SiblingEdits
	Workspace tests.Workspace
}

// Missing is a planned target the index does not hold.
type Missing struct {
	Target string `json:"target"`
	Kind   string `json:"kind"` // symbol or file
	Reason string `json:"reason"`
}

// Ambiguous is a planned symbol name several definitions share.
type Ambiguous struct {
	Target     string   `json:"target"`
	Candidates []string `json:"candidates"`
}

// PlannedSymbol is one planned symbol and the callers its edit must update.
type PlannedSymbol struct {
	Target capability.Target `json:"target"`
	// Callers are the direct sites proven (exact) or inferred at high.
	Callers []impact.Site `json:"callers"`
	// BelowHigh counts the medium and low sites left out of Callers; impact
	// with enumerate lists them.
	BelowHigh int `json:"callers_below_high"`
	// Unlisted counts references spelled like the target and bound to
	// nothing, which no caller list can carry.
	Unlisted int64 `json:"unlisted_references"`
}

// Contract is a route the planned code serves or calls: the boundary other
// services see.
type Contract struct {
	Route  string `json:"route"`
	Role   string `json:"role"` // serves or calls
	Symbol string `json:"symbol"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
}

// DryRun is the plan check for one set of planned symbols and files.
type DryRun struct {
	Symbols   []PlannedSymbol `json:"planned_symbols"`
	Files     []string        `json:"planned_files"`
	Missing   []Missing       `json:"missing"`
	Ambiguous []Ambiguous     `json:"ambiguous,omitempty"`

	Contracts  []Contract           `json:"contracts"`
	Tables     []registry.DataTouch `json:"tables"`
	ConfigKeys []registry.DataTouch `json:"config_keys"`

	PolicyRules []policy.RuleLine `json:"policy_rules"`

	SiblingConflicts []acquiregit.SiblingOverlap `json:"sibling_conflicts"`
	SiblingsSkipped  string                      `json:"worktree_check_skipped,omitempty"`

	TestPlan tests.TestPlan `json:"test_plan"`

	Unknowns []string `json:"unknowns"`
}

// PlanEdit checks a planned edit against the index.
func PlanEdit(ctx context.Context, deps capability.Deps, runID int64, req DryRunRequest) (DryRun, error) {
	if err := deps.Validate(); err != nil {
		return DryRun{}, err
	}
	if req.Data == nil {
		return DryRun{}, errors.New("planchange: a dry run needs its data reader")
	}
	syms, files := dedupe(req.Symbols), dedupe(normalisePaths(req.Files))
	if len(syms)+len(files) == 0 || len(syms) > MaxDryRunTargets || len(files) > MaxDryRunTargets {
		return DryRun{}, fmt.Errorf("%w (got %d symbols, %d files)", ErrPlannedTargets, len(syms), len(files))
	}

	out := DryRun{
		Symbols: []PlannedSymbol{}, Files: []string{}, Missing: []Missing{},
		Contracts: []Contract{}, Tables: []registry.DataTouch{}, ConfigKeys: []registry.DataTouch{},
		PolicyRules: []policy.RuleLine{}, SiblingConflicts: []acquiregit.SiblingOverlap{}, Unknowns: []string{},
	}
	planned := map[string]bool{}
	var ids []int64
	var hits []tests.TestHit
	testsUndetermined := 0

	for _, name := range syms {
		tgt, err := capability.ResolveTarget(ctx, deps, runID, name)
		var amb *capability.AmbiguousTargetError
		switch {
		case errors.Is(err, capability.ErrTargetNotFound):
			out.Missing = append(out.Missing, Missing{Target: name, Kind: "symbol", Reason: NotInIndex})
			continue
		case errors.As(err, &amb):
			a := Ambiguous{Target: name}
			for _, c := range amb.Candidates {
				a.Candidates = append(a.Candidates, fmt.Sprintf("%s (%s:%d)", c.FQN, c.FilePath, c.Line))
			}
			out.Ambiguous = append(out.Ambiguous, a)
			continue
		case err != nil:
			return DryRun{}, err
		}
		ps, err := plannedSymbol(ctx, deps, runID, tgt)
		if err != nil {
			return DryRun{}, err
		}
		out.Symbols = append(out.Symbols, ps)
		ids = append(ids, tgt.SymbolID)
		planned[tgt.FilePath] = true

		rep, err := tests.FindTestsForTarget(ctx, deps, runID, tgt, tests.Options{})
		if err != nil {
			return DryRun{}, fmt.Errorf("planchange: tests for %s: %w", tgt.FQN, err)
		}
		if rep.Undetermined != "" {
			testsUndetermined++
		}
		hits = append(hits, rep.Tests...)
	}

	var fileArgs []string
	for _, f := range files {
		_, err := req.Data.FileByPath(ctx, runID, f)
		switch {
		case errors.Is(err, registry.ErrNotFound):
			out.Missing = append(out.Missing, Missing{Target: f, Kind: "file", Reason: NotInIndex})
			continue
		case err != nil:
			return DryRun{}, err
		}
		planned[f] = true
		fileArgs = append(fileArgs, f)
	}
	for f := range planned {
		out.Files = append(out.Files, f)
	}
	sort.Strings(out.Files)

	if err := out.addContracts(ctx, deps, runID, req.Data, ids); err != nil {
		return DryRun{}, err
	}
	tables, keys, err := req.Data.DataTouchedBy(ctx, runID, ids, fileArgs)
	if err != nil {
		return DryRun{}, err
	}
	out.Tables = append(out.Tables, tables...)
	out.ConfigKeys = append(out.ConfigKeys, keys...)

	governing := map[string]bool{}
	for _, f := range out.Files {
		for _, l := range req.Policy.Governing(f) {
			governing[l.Line] = true
		}
	}
	for _, l := range req.Policy.Lines() {
		if governing[l.Line] {
			out.PolicyRules = append(out.PolicyRules, l)
		}
	}

	out.SiblingConflicts = append(out.SiblingConflicts, req.Siblings.Overlap(out.Files)...)
	out.SiblingsSkipped = req.Siblings.Skipped

	out.TestPlan = tests.MinimalCommands(strongestPerTest(hits), req.Workspace)

	if testsUndetermined > 0 {
		out.Unknowns = append(out.Unknowns, fmt.Sprintf(
			"The tests of %d planned symbol(s) could not be determined from the index; the test command covers the tests it found, not all of them.",
			testsUndetermined))
	}
	if len(fileArgs) > 0 {
		out.Unknowns = append(out.Unknowns,
			"Callers and tests are found for planned symbols only; a planned file contributes its tables, keys, policy rules and worktree conflicts. Name the symbols you will change in it for the rest.")
	}
	if len(out.Missing) > 0 {
		out.Unknowns = append(out.Unknowns, fmt.Sprintf(
			"%d planned target(s) are %s: nothing about them is known, which is not the same as nothing depending on them.",
			len(out.Missing), NotInIndex))
	}
	return out, nil
}

// plannedSymbol is one resolved target with its proven and high callers.
func plannedSymbol(ctx context.Context, deps capability.Deps, runID int64, tgt capability.Target) (PlannedSymbol, error) {
	e, err := impact.Enumerate(ctx, deps, runID, tgt)
	if err != nil {
		return PlannedSymbol{}, err
	}
	ps := PlannedSymbol{Target: tgt, Callers: []impact.Site{}, Unlisted: e.Unlisted}
	for _, s := range e.Sites {
		if s.Confidence.AtLeast(model.ConfidenceHigh) {
			ps.Callers = append(ps.Callers, s)
		} else {
			ps.BelowHigh++
		}
	}
	return ps, nil
}

// addContracts lists the routes the planned symbols serve (a route bound to
// one as its handler) and call (a CONSUMES edge from one to a route).
func (d *DryRun) addContracts(ctx context.Context, deps capability.Deps, runID int64, data DryRunData, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	want := map[int64]string{}
	for _, s := range d.Symbols {
		want[s.Target.SymbolID] = s.Target.Name
	}
	eps, err := data.EndpointReport(ctx, runID)
	if err != nil {
		return fmt.Errorf("planchange: routes: %w", err)
	}
	byID := map[int64]registry.Endpoint{}
	for _, ep := range eps {
		byID[ep.SymbolID] = ep
		if name, ok := want[ep.HandlerID]; ok {
			d.Contracts = append(d.Contracts, Contract{Route: ep.Signature, Role: "serves", Symbol: name, Path: ep.FilePath, Line: ep.Line})
		}
	}
	for _, id := range ids {
		ns, err := deps.Graph.Neighbours(ctx, id, graph.Outgoing, []model.EdgeKind{model.EdgeConsumes}, model.ConfidenceLow)
		if err != nil {
			return fmt.Errorf("planchange: routes called: %w", err)
		}
		for _, n := range ns {
			route := byID[n.SymbolID].Signature
			if route == "" {
				route = fmt.Sprintf("route %d", n.SymbolID)
			}
			d.Contracts = append(d.Contracts, Contract{Route: route, Role: "calls", Symbol: want[id],
				Path: n.Evidence.FilePath, Line: n.Evidence.Range.Start.Line})
		}
	}
	sort.SliceStable(d.Contracts, func(i, j int) bool {
		a, b := d.Contracts[i], d.Contracts[j]
		switch {
		case a.Symbol != b.Symbol:
			return a.Symbol < b.Symbol
		case a.Role != b.Role:
			return a.Role > b.Role
		case a.Route != b.Route:
			return a.Route < b.Route
		}
		return a.Line < b.Line
	})
	return nil
}

// strongestPerTest keeps one hit per test, the most confident, so a test two
// planned symbols share is run once.
func strongestPerTest(hits []tests.TestHit) []tests.TestHit {
	best := map[int64]int{}
	var out []tests.TestHit
	for _, h := range hits {
		i, ok := best[h.ID]
		switch {
		case !ok:
			best[h.ID] = len(out)
			out = append(out, h)
		case h.Confidence.Rank() > out[i].Confidence.Rank():
			out[i] = h
		}
	}
	return out
}

func normalisePaths(in []string) []string {
	out := make([]string, 0, len(in))
	for _, p := range in {
		out = append(out, strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(p)), "./"))
	}
	return out
}

// dedupe trims, drops empties and duplicates, and sorts, so the answer is the
// same for the same targets in any order.
func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
