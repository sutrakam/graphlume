// Package suspect ranks the weakest edges of a graph for human review.
//
// A low-tier edge is a guess. Most guesses are right, and the ones worth a
// look are those that join code which otherwise has nothing to do with each
// other: a call from a Go file into a Python file, or a call between two
// communities that the stronger edges keep apart. This package reads edges
// and returns those candidates, each with the reasons it was picked, ranked so
// the likeliest mistakes come first. It reports; it never changes the index.
package suspect

import (
	"context"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/cluster"
	"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Edge is one relationship with the facts the ranking needs.
type Edge struct {
	Kind       string `json:"kind"`
	Confidence string `json:"confidence"`
	Src        string `json:"src"`
	Dst        string `json:"dst"`
	SrcFile    string `json:"src_file"`
	DstFile    string `json:"dst_file"`
	SrcLang    string `json:"src_language"`
	DstLang    string `json:"dst_language"`
	Line       int    `json:"line"`
}

// Suspect is a low-tier edge with the reasons it deserves review.
type Suspect struct {
	Edge    Edge     `json:"edge"`
	Score   int      `json:"score"`
	Reasons []string `json:"reasons"`
}

const (
	scoreLanguage      = 3
	scoreCommunity     = 2
	scoreUncorroborate = 1
	lowTier            = "low"
)

// Rank returns the low-tier edges that cross languages or communities, best
// candidates first. Communities come from the edges of every other tier, at
// file level, so a guess is judged against what the stronger evidence says
// about the same files. limit <= 0 returns all. total is how many candidates
// there were before the limit, so a caller can say the list was cut.
func Rank(ctx context.Context, edges []Edge, limit int) (suspects []Suspect, total int, err error) {
	type pair struct{ a, b string }
	strong := map[pair]int{}
	seen := map[string]bool{}
	var nodes []metrics.Node
	node := func(f string) {
		if !seen[f] {
			seen[f] = true
			nodes = append(nodes, metrics.Node{Key: f, Kind: model.KindFile})
		}
	}
	for _, e := range edges {
		if e.Confidence == lowTier || e.SrcFile == e.DstFile {
			continue
		}
		strong[pair{e.SrcFile, e.DstFile}]++
		node(e.SrcFile)
		node(e.DstFile)
	}
	pairs := make([]pair, 0, len(strong))
	for p := range strong {
		pairs = append(pairs, p)
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].a != pairs[j].a {
			return pairs[i].a < pairs[j].a
		}
		return pairs[i].b < pairs[j].b
	})
	medges := make([]metrics.Edge, 0, len(pairs))
	for _, p := range pairs {
		medges = append(medges, metrics.Edge{From: p.a, To: p.b, Weight: strong[p]})
	}
	community := map[string]string{}
	if len(medges) > 0 {
		as, err := cluster.Detect(ctx, metrics.NewGraph(nodes, medges), cluster.DefaultOptions())
		if err != nil {
			return nil, 0, fmt.Errorf("suspect edges: %w", err)
		}
		for _, a := range as {
			community[a.Key] = a.ClusterID
		}
	}

	var out []Suspect
	for _, e := range edges {
		if e.Confidence != lowTier || e.SrcFile == e.DstFile {
			continue
		}
		s := Suspect{Edge: e}
		if e.SrcLang != "" && e.DstLang != "" && e.SrcLang != e.DstLang {
			s.Score += scoreLanguage
			s.Reasons = append(s.Reasons, fmt.Sprintf("crosses languages (%s to %s)", e.SrcLang, e.DstLang))
		}
		cs, cd := community[e.SrcFile], community[e.DstFile]
		if cs != "" && cd != "" && cs != cd {
			s.Score += scoreCommunity
			s.Reasons = append(s.Reasons, fmt.Sprintf("crosses communities (%s to %s)", cs, cd))
		}
		if s.Score == 0 {
			continue
		}
		if strong[pair{e.SrcFile, e.DstFile}] == 0 {
			s.Score += scoreUncorroborate
			s.Reasons = append(s.Reasons, "no stronger edge links these two files")
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		a, b := out[i].Edge, out[j].Edge
		if a.SrcFile != b.SrcFile {
			return a.SrcFile < b.SrcFile
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.DstFile < b.DstFile
	})
	total = len(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}
