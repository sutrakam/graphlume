package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// oracleFull indexes tree from scratch and runs the full resolve path.
func oracleFull(t testing.TB, tree map[string]string, withTypes bool) *harness {
	t.Helper()
	h := newHarness(t, tree)
	h.fullResolve(withTypes)
	return h
}

// fullResolve is what `graphlume resolve` runs after a full index.
func (h *harness) fullResolve(withTypes bool) {
	h.t.Helper()
	ctx := context.Background()
	// The typed tier is the one production runs: the repository root is
	// given, so the import aliases and PSR-4 maps are read, as an
	// incremental pass given the root reads them.
	ropts := ResolveOptions{}
	if withTypes {
		ropts.RepoRoot = h.root
	}
	if _, err := Resolve(ctx, h.reg, h.runID, ropts); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.reg.BindTableAccesses(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.reg.BindConfigUsages(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
	if withTypes {
		if out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root}); out.Err != nil {
			h.t.Fatalf("go types: %v", out.Err)
		}
	}
	if err := h.reg.RefreshRunStats(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
	if err := h.reg.RefreshFileRollup(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
}

// oracleEngine is the incremental engine the oracle's refreshes run under.
// GRAPHLUME_TEST_ENGINE=v2 runs the whole oracle (histories, edit classes, the
// equivalence cases, the git replay) under engine v2; unset is v1. CI runs it
// both ways: both engines must leave what a full index leaves.
func oracleEngine() Engine { return EngineFrom(os.Getenv("GRAPHLUME_TEST_ENGINE")) }

// refreshTo turns the harness's tree from `from` into `to` on disk and runs
// Refresh, the path `graphlume index` and `watch` take. tr, when not nil,
// records the selection.
func (h *harness) refreshTo(from, to map[string]string, withTypes bool, tr *SelectionTrace) IncrementalStats {
	h.t.Helper()
	for p := range from {
		if _, ok := to[p]; !ok {
			h.remove(p)
		}
	}
	for p, body := range to {
		if old, ok := from[p]; !ok || old != body {
			h.write(p, body)
		}
	}
	ctx := context.Background()
	if tr != nil {
		ctx = WithSelectionTrace(ctx, tr)
	}
	root := ""
	if withTypes {
		root = h.root
	}
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild, Root: root, Rehash: true, Engine: oracleEngine()})
	if err != nil {
		h.t.Fatal(err)
	}
	if stats.Remaining != 0 {
		h.t.Fatalf("refresh left %d files for a later pass; the oracle compares finished passes only", stats.Remaining)
	}
	return stats
}

func (h *harness) oracle(opts registry.OracleOptions) registry.OracleResult {
	h.t.Helper()
	res, err := h.reg.OracleDigest(context.Background(), h.runID, opts)
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func (h *harness) oracleRows(section string, opts registry.OracleOptions) []string {
	h.t.Helper()
	rows, err := h.reg.OracleRows(context.Background(), h.runID, section, opts)
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func (h *harness) outcomes() map[string]string {
	h.t.Helper()
	m, err := h.reg.ReferenceOutcomesByFile(context.Background(), h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	return m
}

// rowDiff shows at most 20 rows on each side of one section's difference.
func rowDiff(section string, got, want []string) string {
	w := map[string]int{}
	for _, r := range want {
		w[r]++
	}
	var extra []string
	for _, r := range got {
		if w[r] > 0 {
			w[r]--
			continue
		}
		extra = append(extra, r)
	}
	var missing []string
	for r, n := range w {
		for ; n > 0; n-- {
			missing = append(missing, r)
		}
	}
	sort.Strings(missing)
	clip := func(s []string) []string {
		if len(s) > 20 {
			return append(s[:20:20], fmt.Sprintf("... %d more", len(s)-20))
		}
		return s
	}
	return fmt.Sprintf("  section %s: %d rows, full index has %d\n    only incremental:\n      %s\n    only full:\n      %s\n",
		section, len(got), len(want), strings.Join(clip(extra), "\n      "), strings.Join(clip(missing), "\n      "))
}

// compareOracle asserts that every core section of got equals want's; derived
// sections are logged only (README M15: their incremental rule is open).
func compareOracle(t testing.TB, key string, got, want *harness, opts registry.OracleOptions) bool {
	t.Helper()
	g, w := got.oracle(opts), want.oracle(opts)
	core, _ := registry.OracleSectionNames()
	var bad []string
	for _, s := range g.Diff(w) {
		if slices.Contains(core, s) {
			bad = append(bad, s)
		} else {
			t.Logf("%s: derived section %s differs (logged, not asserted)", key, s)
		}
	}
	if len(bad) == 0 {
		oraclePass(t, key)
		return true
	}
	var b strings.Builder
	for _, s := range bad {
		b.WriteString(rowDiff(s, got.oracleRows(s, opts), want.oracleRows(s, opts)))
	}
	oracleFail(t, key, "core sections differ %v\n%s", bad, b.String())
	return false
}

// ruleReport is one selection rule's share of a step.
type ruleReport struct {
	Rule      string  `json:"rule"`
	Selected  int     `json:"selected"`
	Changed   int     `json:"changed"`
	Only      int     `json:"only"`
	Precision float64 `json:"precision"`
}

// oracleReport is one step of a history: what had to be re-resolved, what was.
type oracleReport struct {
	Key      string       `json:"key"`
	Changed  []string     `json:"changed"`
	Selected int          `json:"selected"`
	Missing  []string     `json:"missing"`
	Rules    []ruleReport `json:"rules"`
}

var reportMu sync.Mutex

// writeOracleReport appends rep as one JSON line to $GRAPHLUME_ORACLE_REPORT.
func writeOracleReport(t testing.TB, rep oracleReport) {
	t.Helper()
	path := os.Getenv("GRAPHLUME_ORACLE_REPORT")
	if path == "" {
		return
	}
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	reportMu.Lock()
	defer reportMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: a path the developer names
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
}

// supersetCheck asserts Changed(full) ⊆ Selected(incremental) for one step
// and reports each rule's precision: the share of the files it chose whose
// outcome did change.
func supersetCheck(t testing.TB, key string, before, after map[string]string, tr *SelectionTrace) oracleReport {
	t.Helper()
	changed := registry.ChangedReferenceFiles(before, after)
	selected := tr.Selected()
	rep := oracleReport{Key: key, Changed: changed, Selected: len(selected)}
	for _, p := range changed {
		if !slices.Contains(selected, p) {
			rep.Missing = append(rep.Missing, p)
		}
	}
	rules := tr.Rules()
	chosenBy := map[string]int{}
	for _, files := range rules {
		for _, p := range files {
			chosenBy[p]++
		}
	}
	names := make([]string, 0, len(rules))
	for r := range rules {
		names = append(names, r)
	}
	sort.Strings(names)
	for _, r := range names {
		rr := ruleReport{Rule: r, Selected: len(rules[r])}
		for _, p := range rules[r] {
			if slices.Contains(changed, p) {
				rr.Changed++
			}
			if chosenBy[p] == 1 {
				rr.Only++
			}
		}
		if rr.Selected > 0 {
			rr.Precision = float64(rr.Changed) / float64(rr.Selected)
		}
		rep.Rules = append(rep.Rules, rr)
	}
	if len(rep.Missing) > 0 {
		oracleFail(t, key+"/superset", "files whose reference outcomes changed were not selected: %v (selection by rule: %v)", rep.Missing, rules)
	} else {
		oraclePass(t, key+"/superset")
	}
	writeOracleReport(t, rep)
	return rep
}

// replay walks a history of n trees. Two incremental harnesses (typed and
// plain) start from tree(0) and are refreshed to each next tree; each step is
// compared with full indexes of that tree, and the plain step is checked for
// the superset. A tier that diverges is rebased on the full index so the next
// step tests the next change, not the accumulated one. It returns the steps
// that diverged. Trees are produced on demand so a long history is never all
// in memory.
func replay(t *testing.T, name string, n int, tree func(i int) map[string]string) []int {
	t.Helper()
	return replayWith(t, name, n, false, nil, tree)
}

// replayWith is replay; over makes the typed full index a full rebuild OVER
// the previous step's full index, as `graphlume index --full` is over an
// existing index, instead of an index of the tree from nothing. The two differ
// only where GraphLume keeps the last good compiler proof for a Go package that
// stopped parsing (CarryGoProof): a fresh index of a broken tree has none.
func replayWith(t *testing.T, name string, n int, over bool, onStep func(i int, incremental, full *harness), tree func(i int) map[string]string) []int {
	t.Helper()
	prev := tree(0)
	typed := oracleFull(t, prev, true)
	var prior *harness
	if over {
		prior = oracleFull(t, prev, true)
	}
	plain := oracleFull(t, prev, false)
	before := plain.outcomes()
	var diverged []int
	for i := 1; i < n; i++ {
		cur := tree(i)
		key := fmt.Sprintf("%s/%d", name, i)
		tr := &SelectionTrace{}
		typed.refreshTo(prev, cur, true, nil)
		plain.refreshTo(prev, cur, false, tr)
		var fullTyped *harness
		if over {
			fullTyped = fullOver(t, prior, cur, true)
			prior = fullTyped
		} else {
			fullTyped = oracleFull(t, cur, true)
		}
		fullPlain := oracleFull(t, cur, false)
		if onStep != nil {
			onStep(i, typed, fullTyped)
		}
		okT := compareOracle(t, key+"/typed", typed, fullTyped, registry.OracleOptions{})
		okP := compareOracle(t, key+"/plain", plain, fullPlain, registry.OracleOptions{})
		after := fullPlain.outcomes()
		supersetCheck(t, key, before, after, tr)
		if !okT || !okP {
			diverged = append(diverged, i)
		}
		if !okT {
			typed = fullTyped
			if over {
				typed = oracleFull(t, cur, true) // the prior chain keeps its own index
			}
		}
		if !okP {
			plain = fullPlain
		}
		before, prev = after, cur
	}
	return diverged
}

// TestOracleHarnessSeesADivergence proves the harness can fail: an
// incremental index whose references were left unresolved must not compare
// equal to a full one.
func TestOracleHarnessSeesADivergence(t *testing.T) {
	tree := map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	}
	full := oracleFull(t, tree, false)
	broken := newHarness(t, tree) // indexed, never resolved
	g, w := broken.oracle(registry.OracleOptions{}), full.oracle(registry.OracleOptions{})
	if d := g.Diff(w); !slices.Contains(d, "references") || !slices.Contains(d, "edges") {
		t.Fatalf("an unresolved index compares equal to a resolved one on %v", d)
	}
}
