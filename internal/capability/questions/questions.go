// Package questions turns the places the index is weakest or most connected
// into questions a newcomer can ask next. It adds no way of knowing anything:
// every question names a signal the index already holds and says which one.
package questions

import (
	"context"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/communities"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// MaxQuestions is the most questions one answer carries.
const MaxQuestions = 8

// perKind is how many candidates of each type are read before interleaving.
const perKind = 4

// Kind says which signal a question came from.
type Kind string

const (
	KindAmbiguous   Kind = "ambiguous_edges"
	KindBridge      Kind = "bridge"
	KindIsolated    Kind = "isolated_symbol"
	KindLowCohesion Kind = "low_cohesion_community"
)

// Question is one suggested question and the evidence behind it.
type Question struct {
	Kind     Kind   `json:"kind"`
	Question string `json:"question"`
	// Subject is the name, file or community id the question is about.
	Subject  string `json:"subject"`
	Path     string `json:"path,omitempty"`
	Evidence string `json:"evidence"`
}

// AmbiguousSignal is a name whose references matched several definitions.
type AmbiguousSignal struct {
	Name       string
	References int64
}

// BridgeSignal is a file the file graph runs through.
type BridgeSignal struct {
	Path  string
	Score float64
}

// IsolatedSignal is a definition nothing connects to.
type IsolatedSignal struct {
	Name string
	Path string
	Line int
}

// CohesionSignal is a community that refers outward more than inward.
type CohesionSignal struct {
	ID, Label          string
	Files              int
	Internal, External int
}

// Signals are the candidates of each type, strongest first.
type Signals struct {
	Ambiguous   []AmbiguousSignal
	Bridges     []BridgeSignal
	Isolated    []IsolatedSignal
	LowCohesion []CohesionSignal
}

// Compose interleaves the candidates by type (one of each in turn, in the
// order ambiguous, bridge, isolated, low cohesion) so no one type fills the
// list, and returns at most max questions. A max of zero or above MaxQuestions
// means MaxQuestions. A type with no candidates is skipped.
func Compose(s Signals, max int) []Question {
	if max <= 0 || max > MaxQuestions {
		max = MaxQuestions
	}
	var lanes [4][]Question
	for _, a := range s.Ambiguous {
		lanes[0] = append(lanes[0], Question{
			Kind:     KindAmbiguous,
			Question: fmt.Sprintf("Which %s do the %d unbound references mean?", a.Name, a.References),
			Subject:  a.Name,
			Evidence: fmt.Sprintf("%d reference(s) named %s matched several definitions and none was chosen", a.References, a.Name),
		})
	}
	for _, b := range s.Bridges {
		lanes[1] = append(lanes[1], Question{
			Kind:     KindBridge,
			Question: fmt.Sprintf("What depends on %s, and what breaks if it changes?", b.Path),
			Subject:  b.Path, Path: b.Path,
			Evidence: fmt.Sprintf("PageRank %.4f of the file graph: much of the code refers to it, directly or through others", b.Score),
		})
	}
	for _, i := range s.Isolated {
		lanes[2] = append(lanes[2], Question{
			Kind:     KindIsolated,
			Question: fmt.Sprintf("Is %s used anywhere, or is it dead code?", i.Name),
			Subject:  i.Name, Path: i.Path,
			Evidence: fmt.Sprintf("no relationship starts or ends at %s:%d; a call the index could not bind would look the same", i.Path, i.Line),
		})
	}
	for _, c := range s.LowCohesion {
		lanes[3] = append(lanes[3], Question{
			Kind:     KindLowCohesion,
			Question: fmt.Sprintf("Why does %s refer outside itself more than within?", c.Label),
			Subject:  c.ID, Path: c.ID,
			Evidence: fmt.Sprintf("%d file(s), %d relationship(s) inside and %d crossing out", c.Files, c.Internal, c.External),
		})
	}
	var out []Question
	for round := 0; len(out) < max; round++ {
		added := false
		for _, l := range lanes {
			if round < len(l) && len(out) < max {
				out = append(out, l[round])
				added = true
			}
		}
		if !added {
			break
		}
	}
	return out
}

// Source is what Gather reads: the registry satisfies it.
type Source interface {
	communities.Source
	AmbiguousNames(ctx context.Context, runID int64, limit int) ([]registry.AmbiguousName, error)
	IsolatedSymbols(ctx context.Context, runID int64, limit int) ([]registry.IsolatedSymbol, error)
}

var _ Source = (*registry.Registry)(nil)

// Gather reads the four signals of a run. A failed read leaves that type out
// and is said in the returned notes; it never fails the others.
func Gather(ctx context.Context, src Source, runID int64) (Signals, []string) {
	var s Signals
	var notes []string
	if names, err := src.AmbiguousNames(ctx, runID, perKind); err != nil {
		notes = append(notes, "ambiguous references could not be read: "+err.Error())
	} else {
		for _, n := range names {
			s.Ambiguous = append(s.Ambiguous, AmbiguousSignal{Name: n.Name, References: n.References})
		}
	}
	if syms, err := src.IsolatedSymbols(ctx, runID, perKind); err != nil {
		notes = append(notes, "isolated symbols could not be read: "+err.Error())
	} else {
		for _, i := range syms {
			s.Isolated = append(s.Isolated, IsolatedSignal{Name: i.Name, Path: i.Path, Line: i.Line})
		}
	}
	rep, err := communities.Detect(ctx, src, runID, communities.Options{Limit: 50, Members: -1})
	if err != nil {
		return s, append(notes, "communities could not be computed: "+err.Error())
	}
	for i, c := range rep.Central {
		if i >= perKind {
			break
		}
		s.Bridges = append(s.Bridges, BridgeSignal{Path: c.Path, Score: c.Score})
	}
	var low []CohesionSignal
	for _, c := range rep.Communities {
		// Two files are too few for cohesion to mean anything.
		if c.Files >= 3 && c.External > c.Internal {
			low = append(low, CohesionSignal{ID: c.ID, Label: c.Label, Files: c.Files, Internal: c.Internal, External: c.External})
		}
	}
	sort.SliceStable(low, func(i, j int) bool {
		// Fewest inside per crossing first: a.Internal/a.External < b.Internal/b.External.
		return low[i].Internal*(low[j].External) < low[j].Internal*(low[i].External)
	})
	if len(low) > perKind {
		low = low[:perKind]
	}
	s.LowCohesion = low
	return s, notes
}
