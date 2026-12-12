package compat

import (
	"cmp"
	"slices"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Verdict is how a change affects the things that depend on it.
type Verdict string

const (
	Safe     Verdict = "SAFE"
	Risky    Verdict = "RISKY"
	Breaking Verdict = "BREAKING"
)

func (v Verdict) rank() int {
	switch v {
	case Breaking:
		return 2
	case Risky:
		return 1
	}
	return 0
}

// Rule names the per-kind rule family that produced a change.
type Rule string

const (
	RuleProto     Rule = "proto"
	RuleSQL       Rule = "sql"
	RuleRoute     Rule = "route"
	RuleSignature Rule = "signature"
)

// Route is one HTTP route as the index reports it.
type Route struct {
	// Key is the route as the framework spells it, e.g. "GET /refunds".
	Key     string `json:"key"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Handler string `json:"handler,omitempty"`
}

// Side is one revision of the repository, as plain data.
type Side struct {
	// Files holds the text of the .proto and .sql files, by repository path.
	Files map[string]string
	// Symbols, Paths (file id to path) and Edges are the index's graph.
	Symbols []model.Symbol
	Paths   map[int64]string
	Edges   []model.Edge
	Routes  []Route
}

// Change is one classified difference.
type Change struct {
	Rule    Rule    `json:"rule"`
	Verdict Verdict `json:"verdict"`
	// Subject names what changed: "pay.Refund field 3", "table users column email".
	Subject string `json:"subject"`
	// Message says why this verdict.
	Message string `json:"message"`
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line,omitempty"`
	// Readers are the head-side symbols that still use the subject, as
	// "path:name", sorted and capped at MaxReaders.
	Readers       []string `json:"readers,omitempty"`
	ReadersCapped int      `json:"readers_omitted,omitempty"`
}

// Report is the whole classification.
type Report struct {
	Verdict  Verdict  `json:"verdict"`
	Breaking int      `json:"breaking"`
	Risky    int      `json:"risky"`
	Safe     int      `json:"safe"`
	Changes  []Change `json:"changes"`
	// Notes say what could not be checked.
	Notes []string `json:"notes,omitempty"`
}

// MaxReaders caps the readers named per change.
const MaxReaders = 10

func (r *Report) finish() {
	slices.SortStableFunc(r.Changes, func(a, b Change) int {
		if c := cmp.Compare(b.Verdict.rank(), a.Verdict.rank()); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Line, b.Line); c != 0 {
			return c
		}
		return cmp.Compare(a.Subject, b.Subject)
	})
	r.Verdict = Safe
	for _, c := range r.Changes {
		switch c.Verdict {
		case Breaking:
			r.Breaking++
		case Risky:
			r.Risky++
		default:
			r.Safe++
		}
		if c.Verdict.rank() > r.Verdict.rank() {
			r.Verdict = c.Verdict
		}
	}
}

// Analyze classifies every contract difference between base and head.
func Analyze(base, head Side) Report {
	rep := Report{Changes: []Change{}}
	idx := newReaders(base, head)
	rep.Changes = append(rep.Changes, protoChanges(base.Files, head.Files)...)
	rep.Changes = append(rep.Changes, sqlChanges(base.Files, head.Files, idx)...)
	rep.Changes = append(rep.Changes, routeChanges(base.Routes, head.Routes)...)
	rep.Changes = append(rep.Changes, signatureChanges(base, head, idx)...)
	rep.finish()
	return rep
}
