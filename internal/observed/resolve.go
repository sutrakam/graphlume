package observed

import (
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Edge is an observed call resolved to two indexed symbols.
type Edge struct {
	CallerID int64 `json:"caller_id"`
	CalleeID int64 `json:"callee_id"`
	Call     Call  `json:"call"`
	// Tier is always Tier. It is a field so a JSON consumer reads the tier
	// from the edge instead of assuming it.
	Tier string `json:"tier"`
}

// Resolution is the outcome of matching a profile to an index.
type Resolution struct {
	Edges []Edge `json:"edges"`
	// Unresolved counts calls with an end the index does not hold, or holds
	// more than once under that name and file: left out, not guessed.
	Unresolved int `json:"unresolved"`
}

type target struct {
	id   int64
	path string
}

// Resolve matches calls to symbols by name, and by source file when the
// profiler named one. A profiler's file is an absolute path on the machine
// that ran the program, so it matches on the repository-relative path as a
// suffix. A name that still matches several symbols is skipped.
func Resolve(syms []model.Symbol, filePaths map[int64]string, calls []Call) Resolution {
	byName := map[string][]target{}
	for _, s := range syms {
		switch s.Kind {
		case model.KindFunction, model.KindMethod:
			byName[s.Name] = append(byName[s.Name], target{s.ID, filePaths[s.FileID]})
		}
	}
	find := func(name, file string) (int64, bool) {
		cands := byName[name]
		if file != "" {
			var in []target
			for _, c := range cands {
				if c.path != "" && pathHasSuffix(file, c.path) {
					in = append(in, c)
				}
			}
			cands = in
		}
		if len(cands) != 1 {
			return 0, false
		}
		return cands[0].id, true
	}
	var res Resolution
	for _, c := range calls {
		a, okA := find(c.CallerName, c.CallerFile)
		b, okB := find(c.CalleeName, c.CalleeFile)
		if !okA || !okB || a == b {
			res.Unresolved++
			continue
		}
		res.Edges = append(res.Edges, Edge{CallerID: a, CalleeID: b, Call: c, Tier: Tier})
	}
	return res
}

func pathHasSuffix(file, rel string) bool {
	file, rel = filepath.ToSlash(file), filepath.ToSlash(rel)
	return file == rel || strings.HasSuffix(file, "/"+rel)
}

// Hotness scores each callee by the share of the hottest callee's weight, in
// (0, 1]. Callers are not scored: a caller's cost is its callees' cost, and
// counting it again would rank every entry point above the code that does
// the work.
func Hotness(edges []Edge) map[int64]float64 {
	w := map[int64]int64{}
	var top int64
	for _, e := range edges {
		w[e.CalleeID] += e.Call.Weight
		if w[e.CalleeID] > top {
			top = w[e.CalleeID]
		}
	}
	out := make(map[int64]float64, len(w))
	if top == 0 {
		return out
	}
	for id, v := range w {
		if v > 0 {
			out[id] = float64(v) / float64(top)
		}
	}
	return out
}
