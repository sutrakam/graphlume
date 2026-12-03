package calibration

import (
	"go/parser"
	"go/token"
	"math"
	"strings"
	"testing"
)

func repos(counts ...[2]int) []RepoCount {
	var out []RepoCount
	for i, c := range counts {
		out = append(out, RepoCount{Repo: string(rune('a' + i)), Correct: c[0], Wrong: c[1]})
	}
	return out
}

func TestClusterLBIsDeterministicAndOrderFree(t *testing.T) {
	rs := repos([2]int{90, 10}, [2]int{50, 50}, [2]int{99, 1}, [2]int{70, 30}, [2]int{80, 20})
	a := ClusterLB(rs, 2000, 7)
	rev := append([]RepoCount(nil), rs...)
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	if b := ClusterLB(rev, 2000, 7); a != b {
		t.Fatalf("order changed the bound: %v vs %v", a, b)
	}
	pooled := 389.0 / 500.0
	if a >= pooled || a < 0.5 {
		t.Fatalf("LB %v not below the pooled %v, or implausibly low", a, pooled)
	}
}

func TestClusterLBOfAPerfectCellIsOne(t *testing.T) {
	if lb := ClusterLB(repos([2]int{10, 0}, [2]int{300, 0}), 500, 1); lb != 1 {
		t.Fatalf("lb = %v", lb)
	}
	if lb := ClusterLB(nil, 500, 1); lb != 0 {
		t.Fatalf("empty lb = %v", lb)
	}
}

// One bad repository among good ones pulls the clustered bound well below the
// naive Wilson bound, which treats its 300 wrong edges as independent.
func TestClusteringIsMoreHonestThanWilson(t *testing.T) {
	rs := repos([2]int{1000, 10}, [2]int{1000, 10}, [2]int{1000, 10}, [2]int{1000, 10}, [2]int{100, 300})
	c := Aggregate(Cell{Repos: rs}, DefaultPolicy())
	if c.LB >= c.WilsonLB {
		t.Fatalf("cluster LB %v not below Wilson %v", c.LB, c.WilsonLB)
	}
}

func TestWilson(t *testing.T) {
	if w := Wilson(200, 200); math.Abs(w-0.9867) > 1e-3 {
		t.Fatalf("Wilson(200,200) = %v", w)
	}
	if Wilson(0, 0) != 0 {
		t.Fatal("Wilson(0,0)")
	}
}

func TestDecideTier(t *testing.T) {
	p := DefaultPolicy()
	ok := Row{Repos: 6, N: 500, Coverage: 0.6}
	with := func(lb float64) Row { r := ok; r.LB = lb; return r }
	for name, c := range map[string]struct {
		r          Row
		oracle     bool
		cur        string
		tier, stat string
	}{
		"no oracle caps high":     {with(0.99), false, TierHigh, TierMedium, Uncalibrated},
		"no oracle keeps low":     {with(0.99), false, TierLow, TierLow, Uncalibrated},
		"too few repos":           {Row{Repos: 4, N: 500, Coverage: 0.6, LB: 0.99}, true, TierMedium, TierMedium, Held},
		"too few edges":           {Row{Repos: 6, N: 199, Coverage: 0.6, LB: 0.99}, true, TierMedium, TierMedium, Held},
		"low coverage":            {Row{Repos: 6, N: 500, Coverage: 0.29, LB: 0.99}, true, TierMedium, TierMedium, Held},
		"promote clears margin":   {with(0.93), true, TierMedium, TierHigh, Calibrated},
		"promote inside margin":   {with(0.91), true, TierMedium, TierMedium, Calibrated},
		"keep inside margin":      {with(0.89), true, TierHigh, TierHigh, Calibrated},
		"demote one tier":         {with(0.87), true, TierHigh, TierMedium, Calibrated},
		"demote two tiers":        {with(0.40), true, TierHigh, TierLow, Calibrated},
		"low to medium":           {with(0.55), true, TierLow, TierMedium, Calibrated},
		"low stays inside margin": {with(0.51), true, TierLow, TierLow, Calibrated},
	} {
		tier, st := DecideTier(c.r, c.oracle, c.cur, p)
		if tier != c.tier || st != c.stat {
			t.Errorf("%s: %s/%s, want %s/%s", name, tier, st, c.tier, c.stat)
		}
	}
}

func TestBuildAndGenerateAreReproducible(t *testing.T) {
	cells := []Cell{
		{Language: "go", Reason: "import + receiver type", Observed: TierMedium, Oracle: true,
			Repos: repos([2]int{100, 1}, [2]int{100, 2}, [2]int{100, 0}, [2]int{100, 1}, [2]int{100, 3})},
		{Language: "elixir", Reason: "name match", Observed: TierHigh, Oracle: false, Repos: repos([2]int{0, 0})},
	}
	a, err := Generate(Build(cells, nil, DefaultPolicy()), "c0ffee", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Generate(Build([]Cell{cells[1], cells[0]}, nil, DefaultPolicy()), "c0ffee", "2026-12-02")
	if string(a) != string(b) {
		t.Fatal("the generated table depends on input order")
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "table_gen.go", a, 0); err != nil {
		t.Fatalf("generated source does not parse: %v\n%s", err, a)
	}
	for _, want := range []string{`Language: "elixir", Reason: "name match", Tier: "medium", Status: "uncalibrated"`,
		`Language: "go", Reason: "import + receiver type", Tier: "high", Status: "calibrated"`} {
		if !strings.Contains(string(a), want) {
			t.Errorf("generated table lacks %s:\n%s", want, a)
		}
	}
}

func TestDiffAndChangelog(t *testing.T) {
	old := []Row{{Language: "go", Reason: "r1", Tier: TierMedium}, {Language: "go", Reason: "gone", Tier: TierLow}}
	nw := []Row{{Language: "go", Reason: "r1", Tier: TierHigh, LB: 0.93, N: 500}, {Language: "py", Reason: "new", Tier: TierLow}}
	ch := Diff(old, nw)
	if len(ch) != 3 {
		t.Fatalf("%+v", ch)
	}
	s := RenderChangelog(ch, "abc")
	for _, want := range []string{"`go` `r1`: medium → high (lower bound 0.930, n=500)", "`go` `gone`: low → (resolver default)", "`py` `new`: (resolver default) → low"} {
		if !strings.Contains(s, want) {
			t.Errorf("changelog lacks %q:\n%s", want, s)
		}
	}
	if Diff(nw, nw) != nil || RenderChangelog(nil, "x") != "" {
		t.Fatal("no change must render nothing")
	}
}

// TestCommittedTableIsWellFormed replaces the "starts empty" check now that a
// corpus run has produced the table: every row has a known tier and status,
// no cell appears twice, and the corpus it came from is recorded.
func TestCommittedTableIsWellFormed(t *testing.T) {
	if CorpusHash == "" || len(Table()) == 0 {
		t.Fatal("the committed table is empty; regenerate it with scripts/bench/calibrate")
	}
	seen := map[[2]string]bool{}
	for _, r := range Table() {
		k := [2]string{r.Language, r.Reason}
		if seen[k] {
			t.Errorf("cell %v appears twice", k)
		}
		seen[k] = true
		switch r.Tier {
		case TierHigh, TierMedium, TierLow:
		default:
			t.Errorf("%v: unknown tier %q", k, r.Tier)
		}
		switch r.Status {
		case Calibrated, Held, Uncalibrated:
		default:
			t.Errorf("%v: unknown status %q", k, r.Status)
		}
		if r.Status == Uncalibrated && r.Tier == TierHigh {
			t.Errorf("%v: an uncalibrated cell is capped at medium", k)
		}
	}
}
