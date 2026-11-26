package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestRecallReport prints the gate table for every harness result in
// GRAPHLUME_EVAL_RESULTS (a directory of TestRecallHarness outputs), and the
// §8 verdict per model and surface. GRAPHLUME_EVAL_REPORT, when set, is
// where the Markdown is written.
func TestRecallReport(t *testing.T) {
	dir := os.Getenv("GRAPHLUME_EVAL_RESULTS")
	if dir == "" {
		t.Skip("set GRAPHLUME_EVAL_RESULTS to a directory of harness results")
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no results in %s: %v", dir, err)
	}
	var runs []Run
	for _, p := range paths {
		data, err := os.ReadFile(p) // #nosec G304 -- the operator names the directory
		if err != nil {
			t.Fatal(err)
		}
		var r Run
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		runs = append(runs, r)
	}
	md := Report(runs)
	t.Log("\n" + md)
	if out := os.Getenv("GRAPHLUME_EVAL_REPORT"); out != "" {
		if err := os.WriteFile(out, []byte(md), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Slice is one arm's summary over a subset of queries.
type Slice struct {
	All, NL, Ident, Tune, Held Summary
}

// Slices summarises a over qs.
func Slices(qs []Query, a Arm) Slice {
	sum := func(qs []Query) Summary {
		var ss []Score
		for _, q := range qs {
			ss = append(ss, a.Scores[q.ID])
		}
		return Summarise(ss)
	}
	tune, held := Split(qs)
	return Slice{All: sum(qs), NL: sum(OfKind(qs, KindNL)), Ident: sum(OfKind(qs, KindIdent)),
		Tune: sum(tune), Held: sum(held)}
}

// Verdict is the §8 ship criterion for one model on one surface and arm:
// hybrid recall@5 at least lexical + 5 points on two corpora or more, and
// no corpus losing more than 1 point on its ident queries.
type Verdict struct {
	Model, Surface, Arm string
	Gains               map[string]float64 // corpus -> hybrid - lexical, all queries
	IdentDelta          map[string]float64 // corpus -> hybrid - lexical, ident queries
	Pass                bool
}

// Judge applies the criterion to runs, for the hybrid arm named arm against
// the lexical arm of the same surface, over the queries pick selects.
func Judge(runs []Run, surface, arm string, pick func([]Query) []Query) []Verdict {
	by := map[string]*Verdict{}
	var models []string
	for _, r := range runs {
		lex, hyb := findArm(r, surface, "lexical"), findArm(r, surface, arm)
		if lex == nil || hyb == nil {
			continue
		}
		v := by[r.Model]
		if v == nil {
			v = &Verdict{Model: r.Model, Surface: surface, Arm: arm, Gains: map[string]float64{}, IdentDelta: map[string]float64{}}
			by[r.Model] = v
			models = append(models, r.Model)
		}
		qs := pick(r.Queries)
		l, h := Slices(qs, *lex), Slices(qs, *hyb)
		v.Gains[r.Corpus] = h.All.RecallAt - l.All.RecallAt
		v.IdentDelta[r.Corpus] = h.Ident.RecallAt - l.Ident.RecallAt
	}
	sort.Strings(models)
	var out []Verdict
	for _, m := range models {
		v := by[m]
		wins, losses := 0, 0
		for c, g := range v.Gains {
			if g >= 5-1e-9 {
				wins++
			}
			if v.IdentDelta[c] < -1-1e-9 {
				losses++
			}
		}
		v.Pass = wins >= 2 && losses == 0
		out = append(out, *v)
	}
	return out
}

func findArm(r Run, surface, arm string) *Arm {
	for i := range r.Arms {
		if r.Arms[i].Surface == surface && r.Arms[i].Arm == arm {
			return &r.Arms[i]
		}
	}
	return nil
}

// Report renders runs as the gate table and verdicts.
func Report(runs []Run) string {
	sort.Slice(runs, func(i, j int) bool {
		if runs[i].Corpus != runs[j].Corpus {
			return runs[i].Corpus < runs[j].Corpus
		}
		return runs[i].Model < runs[j].Model
	})
	var b strings.Builder
	b.WriteString("| corpus | model | surface | arm | n | R@5 | MRR | nl R@5 | ident R@5 | tune R@5 | held R@5 |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
	arms := map[string]bool{}
	for _, r := range runs {
		for _, a := range r.Arms {
			s := Slices(r.Queries, a)
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %d | %.1f | %.1f | %.1f | %.1f | %.1f | %.1f |\n",
				r.Corpus, r.Model, a.Surface, a.Arm, s.All.N, s.All.RecallAt, s.All.MRR,
				s.NL.RecallAt, s.Ident.RecallAt, s.Tune.RecallAt, s.Held.RecallAt)
			if a.Arm != "lexical" {
				arms[a.Surface+"\x00"+a.Arm] = true
			}
		}
	}
	keys := make([]string, 0, len(arms))
	for k := range arms {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	all := func(qs []Query) []Query { return qs }
	held := func(qs []Query) []Query { _, h := Split(qs); return h }
	for _, pick := range []struct {
		name string
		f    func([]Query) []Query
	}{{"all queries", all}, {"held-out half", held}} {
		fmt.Fprintf(&b, "\nVerdicts (%s): gain = R@5(arm) - R@5(lexical) per corpus; ident = the same on ident queries.\n\n", pick.name)
		b.WriteString("| model | surface | arm | gains | ident deltas | pass |\n|---|---|---|---|---|---|\n")
		for _, k := range keys {
			parts := strings.SplitN(k, "\x00", 2)
			for _, v := range Judge(runs, parts[0], parts[1], pick.f) {
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %v |\n", v.Model, v.Surface, v.Arm,
					deltas(v.Gains), deltas(v.IdentDelta), v.Pass)
			}
		}
	}
	b.WriteString("\nSelection on the tuning half, reported on the held-out half (per model and surface: the arm with the\n" +
		"most corpora gaining 5 points on the tuning half without an ident loss over 1 point, then the largest total gain).\n\n")
	b.WriteString("| model | surface | chosen arm | tuning gains | held-out gains | held-out ident deltas | held-out pass |\n|---|---|---|---|---|---|---|\n")
	for _, surface := range []string{"context", "search"} {
		for _, sel := range SelectOnTune(runs, surface) {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %v |\n", sel.Tune.Model, surface, sel.Tune.Arm,
				deltas(sel.Tune.Gains), deltas(sel.Held.Gains), deltas(sel.Held.IdentDelta), sel.Held.Pass)
		}
	}
	return b.String()
}

// Selection is the arm chosen on the tuning half and its held-out verdict.
type Selection struct{ Tune, Held Verdict }

// SelectOnTune picks, per model, the arm of surface that best meets the
// criterion on the tuning half, and judges it on the held-out half.
func SelectOnTune(runs []Run, surface string) []Selection {
	tuneHalf := func(qs []Query) []Query { t, _ := Split(qs); return t }
	heldHalf := func(qs []Query) []Query { _, h := Split(qs); return h }
	var names []string
	seen := map[string]bool{}
	for _, r := range runs {
		for _, a := range r.Arms {
			if a.Surface == surface && a.Arm != "lexical" && !seen[a.Arm] {
				seen[a.Arm] = true
				names = append(names, a.Arm)
			}
		}
	}
	sort.Strings(names)
	type key struct {
		wins, ok int
		total    float64
	}
	best := map[string]Selection{}
	bestKey := map[string]key{}
	var models []string
	for _, arm := range names {
		for _, v := range Judge(runs, surface, arm, tuneHalf) {
			k := key{}
			for c, g := range v.Gains {
				if g >= 5-1e-9 {
					k.wins++
				}
				if v.IdentDelta[c] >= -1-1e-9 {
					k.ok++
				}
				k.total += g
			}
			cur, have := bestKey[v.Model]
			if !have {
				models = append(models, v.Model)
			}
			if !have || k.ok > cur.ok || (k.ok == cur.ok && (k.wins > cur.wins || (k.wins == cur.wins && k.total > cur.total+1e-9))) {
				bestKey[v.Model] = k
				var held Verdict
				for _, h := range Judge(runs, surface, arm, heldHalf) {
					if h.Model == v.Model {
						held = h
					}
				}
				best[v.Model] = Selection{Tune: v, Held: held}
			}
		}
	}
	sort.Strings(models)
	out := make([]Selection, 0, len(models))
	for _, m := range models {
		out = append(out, best[m])
	}
	return out
}

func deltas(m map[string]float64) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %+.1f", k, m[k]))
	}
	return strings.Join(parts, ", ")
}
