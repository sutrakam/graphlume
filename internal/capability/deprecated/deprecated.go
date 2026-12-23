// Package deprecated lists the definitions their authors marked deprecated and,
// for each, the callers the index still holds, counted by confidence tier.
//
// The marker is read by internal/parse (model.Symbol.Deprecated): a Go
// `Deprecated:` doc paragraph, `@Deprecated`, JSDoc or TSDoc `@deprecated`, C#
// `[Obsolete]`, Rust `#[deprecated]` and Python `warnings.deprecated`. This
// package only joins that flag to the edges that reach the symbol.
//
// What it says and does not say: a caller is an edge of a dependency kind the
// index holds, and its tier is the edge's confidence, so a low caller is a name
// match that may not exist. A use the index cannot bind (reflection, a string
// registry, another repository) is missing, so an empty caller list means "no
// caller in the index", not "safe to remove". A caller that is itself marked
// deprecated is left out: code on its way out is not what a migration chases.
package deprecated

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Registry is the index read surface the report needs.
type Registry interface {
	Files(ctx context.Context, runID int64) ([]model.File, error)
	DeprecatedSymbols(ctx context.Context, runID int64) ([]model.Symbol, error)
	EdgeRowsInto(ctx context.Context, runID int64, dstIDs []int64) ([]model.Edge, error)
	SymbolRowsByIDs(ctx context.Context, runID int64, ids []int64) ([]model.Symbol, error)
}

// DefaultLimit is how many deprecated definitions a report lists.
const DefaultLimit = 50

// Limits is the caveat every report carries.
const Limits = "Callers are the dependency edges the index holds for each deprecated definition, graded by the edge's confidence. A use the index cannot bind (reflection, a name looked up at run time, another repository) is not counted, so no caller listed does not mean no caller exists."

// Options narrows a report.
type Options struct {
	// Path keeps definitions under this path prefix.
	Path string
	// Limit bounds the definitions listed. 0 means DefaultLimit.
	Limit int
	// MinConfidence drops callers weaker than this. Empty keeps every tier.
	MinConfidence model.Confidence
}

// Caller is one place that still reaches a deprecated definition.
type Caller struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Line       int    `json:"line"`
	Kind       string `json:"kind"`
	Confidence string `json:"confidence"`
}

// Entry is one deprecated definition and its remaining callers.
type Entry struct {
	Name    string   `json:"name"`
	FQN     string   `json:"fqn"`
	Kind    string   `json:"kind"`
	Path    string   `json:"path"`
	Line    int      `json:"line"`
	Callers []Caller `json:"callers"`
	// ByTier counts Callers by confidence.
	ByTier map[string]int `json:"by_tier"`
}

// Report is the deprecated report.
type Report struct {
	// Deprecated is how many deprecated definitions the index holds under
	// Options.Path, before Limit.
	Deprecated int     `json:"deprecated"`
	Entries    []Entry `json:"entries"`
	// Callers and ByTier total the callers over every deprecated definition,
	// not only the listed ones.
	Callers   int            `json:"callers"`
	ByTier    map[string]int `json:"by_tier"`
	Truncated bool           `json:"truncated,omitempty"`
	Limits    string         `json:"limits"`
}

// Find builds the report for one index run. It reads the deprecated
// definitions, the edges into them and those edges' sources, not the whole
// index: few definitions of a repository are deprecated, and on an index of
// 250,000 symbols reading every symbol and edge took 7 seconds.
func Find(ctx context.Context, reg Registry, runID int64, o Options) (Report, error) {
	files, err := reg.Files(ctx, runID)
	if err != nil {
		return Report{}, fmt.Errorf("deprecated: files: %w", err)
	}
	syms, err := reg.DeprecatedSymbols(ctx, runID)
	if err != nil {
		return Report{}, fmt.Errorf("deprecated: symbols: %w", err)
	}
	ids := make([]int64, len(syms))
	for i := range syms {
		ids[i] = syms[i].ID
	}
	edges, err := reg.EdgeRowsInto(ctx, runID, ids)
	if err != nil {
		return Report{}, fmt.Errorf("deprecated: edges: %w", err)
	}
	var srcIDs []int64
	seen := map[int64]bool{}
	for _, e := range edges {
		if !seen[e.SrcID] {
			seen[e.SrcID] = true
			srcIDs = append(srcIDs, e.SrcID)
		}
	}
	sources, err := reg.SymbolRowsByIDs(ctx, runID, srcIDs)
	if err != nil {
		return Report{}, fmt.Errorf("deprecated: callers: %w", err)
	}
	path := make(map[int64]string, len(files))
	for _, f := range files {
		path[f.ID] = f.Path
	}
	byID := make(map[int64]*model.Symbol, len(sources))
	for i := range sources {
		byID[sources[i].ID] = &sources[i]
	}
	deps := map[string]bool{}
	for _, k := range model.DependencyKinds {
		deps[k] = true
	}
	floor := o.MinConfidence.Rank()
	callers := map[int64][]Caller{}
	for _, e := range edges {
		src := byID[e.SrcID]
		if src == nil || src.Deprecated {
			continue
		}
		if !deps[string(e.Kind)] || e.Confidence.Rank() < floor {
			continue
		}
		file, line := e.Evidence.FilePath, e.Evidence.Range.Start.Line
		if file == "" {
			file, line = path[src.FileID], src.Range.Start.Line
		}
		callers[e.DstID] = append(callers[e.DstID], Caller{
			Name: src.Name, Path: file, Line: line,
			Kind: strings.ToLower(string(e.Kind)), Confidence: string(e.Confidence),
		})
	}
	rep := Report{Entries: []Entry{}, ByTier: map[string]int{}, Limits: Limits}
	for i := range syms {
		s := &syms[i]
		if !strings.HasPrefix(path[s.FileID], o.Path) {
			continue
		}
		rep.Deprecated++
		cs := callers[s.ID]
		sort.Slice(cs, func(a, b int) bool {
			if cs[a].Path != cs[b].Path {
				return cs[a].Path < cs[b].Path
			}
			return cs[a].Line < cs[b].Line
		})
		en := Entry{Name: s.Name, FQN: s.FQN, Kind: string(s.Kind), Path: path[s.FileID],
			Line: s.Range.Start.Line, Callers: cs, ByTier: map[string]int{}}
		if en.Callers == nil {
			en.Callers = []Caller{}
		}
		for _, c := range cs {
			en.ByTier[c.Confidence]++
			rep.ByTier[c.Confidence]++
			rep.Callers++
		}
		rep.Entries = append(rep.Entries, en)
	}
	sort.SliceStable(rep.Entries, func(a, b int) bool {
		if len(rep.Entries[a].Callers) != len(rep.Entries[b].Callers) {
			return len(rep.Entries[a].Callers) > len(rep.Entries[b].Callers)
		}
		return rep.Entries[a].Path < rep.Entries[b].Path
	})
	limit := o.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	if len(rep.Entries) > limit {
		rep.Entries, rep.Truncated = rep.Entries[:limit], true
	}
	return rep, nil
}
