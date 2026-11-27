package impact

import (
	"context"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// # Enumeration
//
// A signature change is finished when every site that names the target has
// been updated, so the question after "what does this put at risk" is "list
// every one of those sites, and say which I can trust". Enumerate answers it:
// each direct site, at every confidence, in one of three buckets.
//
//   - compiler_proven: the edge is `exact`. A compiler proved the site names
//     the target. It still needs its new arguments chosen by someone: proof
//     that a call exists is not proof that a mechanical rewrite of it is right.
//   - review_required: `high` or `medium`. The site was inferred and is
//     probably real; read it before changing it.
//   - low_confidence: `low`. Usually a name match. It is listed, never
//     dropped, because a site left out of the list is a site left unedited.
//
// There is no confidence floor here, unlike the impact walk: the floor exists
// to keep a blast radius readable, and an enumeration that hid its weakest
// rows would be the one list that has to be complete.

// Bucket is the confidence class of one enumerated site.
type Bucket string

const (
	BucketCompilerProven Bucket = "compiler_proven"
	BucketReviewRequired Bucket = "review_required"
	BucketLowConfidence  Bucket = "low_confidence"
)

// buckets are the buckets in the order they are listed.
var buckets = []Bucket{BucketCompilerProven, BucketReviewRequired, BucketLowConfidence}

// BucketOf classes a confidence. An unrecognised confidence is low: what the
// index cannot name a strength for is not evidence to rely on.
func BucketOf(c model.Confidence) Bucket {
	switch c {
	case model.ConfidenceExact:
		return BucketCompilerProven
	case model.ConfidenceHigh, model.ConfidenceMedium:
		return BucketReviewRequired
	}
	return BucketLowConfidence
}

// Site is one place that names the target directly.
type Site struct {
	// Caller is the definition the site is in. Its ID is set even when the
	// symbol table has no row for it (Name is then empty).
	Caller     capability.Symbol `json:"caller"`
	Via        model.EdgeKind    `json:"via"`
	Confidence model.Confidence  `json:"confidence"`
	Bucket     Bucket            `json:"bucket"`
	File       string            `json:"file"`
	Line       int               `json:"line"`
}

// BucketCounts counts every site in each bucket, across all pages.
type BucketCounts struct {
	CompilerProven int `json:"compiler_proven"`
	ReviewRequired int `json:"review_required"`
	LowConfidence  int `json:"low_confidence"`
}

func (c *BucketCounts) add(b Bucket) {
	switch b {
	case BucketCompilerProven:
		c.CompilerProven++
	case BucketReviewRequired:
		c.ReviewRequired++
	default:
		c.LowConfidence++
	}
}

// Enumeration is every direct site of a target, bucketed.
type Enumeration struct {
	Target capability.Target `json:"target"`
	Counts BucketCounts      `json:"counts"`

	// Sites are ordered bucket by bucket (compiler_proven, review_required,
	// low_confidence), then by file, line, caller and edge kind.
	Sites []Site `json:"-"`

	// Truncated is set when the graph cut the site scan at its ceiling; the
	// counts are then lower bounds.
	Truncated       bool   `json:"truncated"`
	TruncatedReason string `json:"truncated_reason,omitempty"`

	// Unlisted counts references spelled like the target that the index did
	// not bind to it, so they are in no bucket; UnlistedReason says why.
	Unlisted       int64  `json:"unlisted_references"`
	UnlistedReason string `json:"unlisted_reason,omitempty"`
}

// Notes are what a reader must know to act on the enumeration.
func (e Enumeration) Notes() []string {
	notes := []string{
		"compiler_proven sites were proven by a compiler to name the target; each still needs its new arguments chosen, so a proven site is not a safe automated rewrite.",
		"review_required sites (high or medium) were inferred: read each before changing it. low_confidence sites are usually name matches and are listed so none is left unedited.",
	}
	if e.Truncated {
		notes = append(notes, "The site scan was cut ("+e.TruncatedReason+"), so every count is a lower bound.")
	}
	if e.UnlistedReason != "" {
		notes = append(notes, "Not in any bucket: "+e.UnlistedReason+".")
	}
	return append(notes, "An empty bucket is unresolved, not proof that no such site exists.")
}

// DefaultEnumerateLimit and MaxEnumerateLimit bound one page.
const (
	DefaultEnumerateLimit = 100
	MaxEnumerateLimit     = 1000
)

// EnumerationPage is one page of an enumeration, still bucketed.
type EnumerationPage struct {
	Target         capability.Target `json:"target"`
	Counts         BucketCounts      `json:"counts"`
	CompilerProven []Site            `json:"compiler_proven"`
	ReviewRequired []Site            `json:"review_required"`
	LowConfidence  []Site            `json:"low_confidence"`

	Total  int `json:"total"`
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
	// NextOffset continues after this page; zero when it reaches the end.
	NextOffset int `json:"next_offset,omitempty"`

	Truncated       bool     `json:"truncated"`
	TruncatedReason string   `json:"truncated_reason,omitempty"`
	Unlisted        int64    `json:"unlisted_references"`
	Notes           []string `json:"notes"`
}

// Page returns the sites from offset, at most limit of them (DefaultEnumerateLimit
// when limit <= 0, MaxEnumerateLimit at most). The counts are always the
// whole enumeration's.
func (e Enumeration) Page(offset, limit int) EnumerationPage {
	switch {
	case limit <= 0:
		limit = DefaultEnumerateLimit
	case limit > MaxEnumerateLimit:
		limit = MaxEnumerateLimit
	}
	offset = max(offset, 0)
	p := EnumerationPage{
		Target: e.Target, Counts: e.Counts,
		CompilerProven: []Site{}, ReviewRequired: []Site{}, LowConfidence: []Site{},
		Total: len(e.Sites), Offset: offset, Limit: limit,
		Truncated: e.Truncated, TruncatedReason: e.TruncatedReason,
		Unlisted: e.Unlisted, Notes: e.Notes(),
	}
	end := min(offset+limit, len(e.Sites))
	for _, s := range e.Sites[min(offset, end):end] {
		switch s.Bucket {
		case BucketCompilerProven:
			p.CompilerProven = append(p.CompilerProven, s)
		case BucketReviewRequired:
			p.ReviewRequired = append(p.ReviewRequired, s)
		default:
			p.LowConfidence = append(p.LowConfidence, s)
		}
	}
	if end < len(e.Sites) {
		p.NextOffset = end
	}
	return p
}

// Enumerate lists every direct site of tgt, at every confidence, over the
// edge kinds the impact walk follows (DefaultKinds).
func Enumerate(ctx context.Context, deps capability.Deps, runID int64, tgt capability.Target) (Enumeration, error) {
	if err := deps.Validate(); err != nil {
		return Enumeration{}, err
	}
	if tgt.SymbolID == 0 {
		return Enumeration{}, fmt.Errorf("impact: %w: the target carries no symbol id", capability.ErrTargetNotFound)
	}
	ns, cut, why, err := capability.NeighboursChecked(ctx, deps.Graph, tgt.SymbolID, graph.Incoming,
		DefaultKinds, model.ConfidenceLow)
	if err != nil {
		return Enumeration{}, fmt.Errorf("impact: sites of %s: %w", tgt.FQN, err)
	}
	idx, err := deps.SymbolIndex(ctx, runID)
	if err != nil {
		return Enumeration{}, err
	}
	e := Enumeration{Target: tgt, Truncated: cut, TruncatedReason: why, Sites: make([]Site, 0, len(ns))}
	for _, n := range ns {
		caller, ok := idx.Lookup(n.SymbolID)
		if !ok {
			caller = capability.Symbol{ID: n.SymbolID}
		}
		b := BucketOf(n.Confidence)
		e.Counts.add(b)
		e.Sites = append(e.Sites, Site{
			Caller: caller, Via: n.Kind, Confidence: n.Confidence, Bucket: b,
			File: n.Evidence.FilePath, Line: n.Evidence.Range.Start.Line,
		})
	}
	rank := map[Bucket]int{}
	for i, b := range buckets {
		rank[b] = i
	}
	sort.Slice(e.Sites, func(i, j int) bool {
		a, b := e.Sites[i], e.Sites[j]
		switch {
		case a.Bucket != b.Bucket:
			return rank[a.Bucket] < rank[b.Bucket]
		case a.File != b.File:
			return a.File < b.File
		case a.Line != b.Line:
			return a.Line < b.Line
		case a.Caller.ID != b.Caller.ID:
			return a.Caller.ID < b.Caller.ID
		}
		return a.Via < b.Via
	})

	binding, err := deps.TargetBinding(ctx, runID, tgt)
	if err != nil {
		return Enumeration{}, err
	}
	e.Unlisted = binding.Unlisted()
	e.UnlistedReason = binding.UnlistedSentence()
	return e, nil
}
