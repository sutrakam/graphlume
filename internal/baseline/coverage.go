package baseline

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

// Coverage decomposes compiler proof against what the installed indexers
// could prove; see the table in Task 18 of the W0 plan.
type Coverage struct {
	Edges              int64                   `json:"e_total"`
	LangIndexed        int64                   `json:"e_lang_indexed"`
	OK                 int64                   `json:"e_ok"`
	ProvenNow          int64                   `json:"e_proven_now"`
	Ceiling            float64                 `json:"ceiling"`
	Coverage           float64                 `json:"coverage"`
	JoinUnmatchedShare float64                 `json:"join_unmatched_share"`
	ByLanguage         map[string]LangCoverage `json:"by_language,omitempty"`
}

type LangCoverage struct {
	Edges  int64 `json:"edges"`
	Proven int64 `json:"proven"`
}

// FileEdges is one file's call and reference edges and how many of them a
// compiler proved.
type FileEdges struct {
	Path     string
	Language string
	Edges    int64
	Proven   int64
}

// FileEdgeCounts reads every file's CALLS and REFERENCES edges in run runID.
func FileEdgeCounts(ctx context.Context, db *sql.DB, runID int64) ([]FileEdges, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT f.path, f.language, count(*),
		       COALESCE(SUM(CASE WHEN e.confidence = 'exact' AND e.source = 'compiler' THEN 1 ELSE 0 END), 0)
		  FROM edges_v e
		  JOIN files f ON f.index_run_id = e.index_run_id AND f.path = e.evidence_file
		 WHERE e.index_run_id = ? AND e.kind IN ('CALLS', 'REFERENCES')
		 GROUP BY f.id`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []FileEdges
	for rows.Next() {
		var f FileEdges
		if err := rows.Scan(&f.Path, &f.Language, &f.Edges, &f.Proven); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func inDir(path, dir string) bool {
	return dir == "" || dir == "." || path == dir || strings.HasPrefix(path, dir+"/")
}

// Decompose attributes each file to the installed indexer that reads it (the
// deepest project directory holding it, of a step whose language family has
// the file's language and that was not skipped with missingCode).
func Decompose(files []FileEdges, steps []enrich.Step, family func(string) map[string]bool, missingCode string) Coverage {
	c := Coverage{ByLanguage: map[string]LangCoverage{}}
	var matched, unmatched int
	for _, st := range steps {
		matched += st.SymbolsMatched
		unmatched += st.SymbolsUnmatched
	}
	for _, f := range files {
		c.Edges += f.Edges
		var best *enrich.Step
		for i := range steps {
			st := &steps[i]
			if st.Code == missingCode || !family(st.Language)[f.Language] || !inDir(f.Path, st.Project) {
				continue
			}
			if best == nil || len(st.Project) > len(best.Project) {
				best = st
			}
		}
		if best == nil {
			continue
		}
		c.LangIndexed += f.Edges
		c.ProvenNow += f.Proven
		if best.Status == "done" || best.Status == "reused" {
			c.OK += f.Edges
		}
		lc := c.ByLanguage[best.Language]
		lc.Edges += f.Edges
		lc.Proven += f.Proven
		c.ByLanguage[best.Language] = lc
	}
	if c.Edges > 0 {
		c.Ceiling = float64(c.LangIndexed) / float64(c.Edges)
	}
	if c.LangIndexed > 0 {
		c.Coverage = float64(c.ProvenNow) / float64(c.LangIndexed)
	}
	if matched+unmatched > 0 {
		c.JoinUnmatchedShare = float64(unmatched) / float64(matched+unmatched)
	}
	return c
}

// RC6Run is one repetition of one condition: its coverage samples in time
// order (the last is the final), the busy and given-up lock waits it logged,
// and its final join-unmatched share.
type RC6Run struct {
	Coverage  []float64
	Busy      int
	Unmatched float64
}

// RC6Verdict is the decision rule's result.
type RC6Verdict struct {
	H1        string   `json:"h1"` // holds, disproven, inconclusive
	H0b       bool     `json:"h0b"`
	H0c       bool     `json:"h0c"`
	CovA      float64  `json:"cov_a"`
	CovB      float64  `json:"cov_b"`
	CovC      float64  `json:"cov_c"`
	BusyB     int      `json:"busy_b"`
	Unmatched float64  `json:"unmatched"`
	Notes     []string `json:"notes,omitempty"`
}

func sawtoothCycles(v []float64, eps float64) int {
	cycles, rising := 0, false
	for i := 1; i < len(v); i++ {
		d := v[i] - v[i-1]
		switch {
		case d > eps:
			rising = true
		case d < -eps && rising:
			cycles++
			rising = false
		}
	}
	return cycles
}

func finals(runs []RC6Run) []float64 {
	var out []float64
	for _, r := range runs {
		if len(r.Coverage) > 0 {
			out = append(out, r.Coverage[len(r.Coverage)-1])
		}
	}
	return out
}

func medianOr0(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	c := append([]float64(nil), v...)
	sort.Float64s(c)
	n := len(c)
	if n%2 == 1 {
		return c[n/2]
	}
	return (c[n/2-1] + c[n/2]) / 2
}

// DecideRC6 applies the decision rule to the three conditions.
func DecideRC6(a, b, c []RC6Run) RC6Verdict {
	v := RC6Verdict{CovA: medianOr0(finals(a)), CovB: medianOr0(finals(b)), CovC: medianOr0(finals(c))}
	var unmatched []float64
	for _, set := range [][]RC6Run{a, b, c} {
		for _, r := range set {
			unmatched = append(unmatched, r.Unmatched)
		}
	}
	for _, r := range b {
		v.BusyB += r.Busy
	}
	v.Unmatched = medianOr0(unmatched)
	switch {
	case v.CovA-v.CovB >= 0.05 && v.BusyB > 0 && math.Abs(v.CovC-v.CovA) <= 0.02:
		v.H1 = "holds"
	case math.Abs(1-v.CovA) <= 0.02 && math.Abs(1-v.CovB) <= 0.02:
		v.H1 = "disproven"
	default:
		v.H1 = "inconclusive"
		if v.CovA-v.CovB >= 0.05 && v.BusyB == 0 {
			v.Notes = append(v.Notes, "B lost coverage without logging a lock wait: look past the lock")
		}
		if v.CovA-v.CovB >= 0.05 && math.Abs(v.CovC-v.CovA) > 0.02 {
			v.Notes = append(v.Notes, "waiting longer (C) did not recover A's coverage")
		}
	}
	v.H0b = v.Unmatched > 0.10
	for _, r := range b {
		if sawtoothCycles(r.Coverage, 0.002) >= 2 {
			v.H0c = true
		}
	}
	return v
}
