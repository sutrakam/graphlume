package accuracy

import "context"

// Cell is the score of one kind in one tier.
type Cell struct {
	Predicted int // edges GraphLume produced at this tier
	Correct   int // of those, edges present in the truth
	Found     int // truth edges GraphLume produced at this tier
}

// Precision is Correct/Predicted; ok is false when nothing was predicted.
func (c Cell) Precision() (float64, bool) {
	if c.Predicted == 0 {
		return 0, false
	}
	return float64(c.Correct) / float64(c.Predicted), true
}

// Result is the score of one corpus.
type Result struct {
	Language   string
	Provenance string
	Truth      map[string]int             // kind -> truth edges
	Recalled   map[string]int             // kind -> truth edges found at any tier
	Cells      map[string]map[string]Cell // kind -> tier -> cell
}

// Recall is the share of truth edges of kind found at any tier; ok is false
// when the truth has none.
func (r Result) Recall(kind string) (float64, bool) {
	if r.Truth[kind] == 0 {
		return 0, false
	}
	return float64(r.Recalled[kind]) / float64(r.Truth[kind]), true
}

func scoreKind(k string) string {
	switch k {
	case "EXTENDS", "IMPLEMENTS":
		return "INHERITS"
	}
	return k
}

// Score compares produced edges with the truth. Edges are compared as sets of
// (kind, from, to); a pair produced twice counts once, at its best tier.
func Score(t Truth, got []Edge) Result {
	r := Result{
		Language: t.Language, Provenance: t.Provenance,
		Truth: map[string]int{}, Recalled: map[string]int{},
		Cells: map[string]map[string]Cell{},
	}
	for _, k := range Kinds {
		r.Cells[k] = map[string]Cell{}
	}
	type key struct{ k, f, t string }
	truth := map[key]bool{}
	for _, e := range t.Edges {
		kk := key{e.Kind, e.From, e.To}
		if !truth[kk] {
			truth[kk] = true
			r.Truth[e.Kind]++
		}
	}
	best := map[key]int{} // lowest tier index wins
	for _, e := range got {
		k := scoreKind(e.Kind)
		if !contains(Kinds, k) {
			continue
		}
		ti := tierIndex(e.Confidence)
		kk := key{k, e.From, e.To}
		if cur, ok := best[kk]; !ok || ti < cur {
			best[kk] = ti
		}
	}
	for kk, ti := range best {
		c := r.Cells[kk.k][Tiers[ti]]
		c.Predicted++
		if truth[kk] {
			c.Correct++
			c.Found++
			r.Recalled[kk.k]++
		}
		r.Cells[kk.k][Tiers[ti]] = c
	}
	return r
}

func tierIndex(conf string) int {
	for i, t := range Tiers {
		if t == conf {
			return i
		}
	}
	return len(Tiers) - 1
}

// ScoreCorpus indexes dir and scores it against its truth.json.
func ScoreCorpus(ctx context.Context, dir string) (Result, error) {
	t, err := LoadTruth(dir)
	if err != nil {
		return Result{}, err
	}
	got, err := IndexEdges(ctx, dir)
	if err != nil {
		return Result{}, err
	}
	return Score(t, got), nil
}
