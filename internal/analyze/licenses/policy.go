package licenses

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// Policy is a project's licence rules, read from .graphlume/licenses.yml.
//
//	allow: [MIT, Apache-2.0]      # when non-empty, every other id is denied
//	deny: [AGPL-3.0-only]         # always denied
//	review: [MPL-2.0]             # needs a person's decision
//	exceptions:
//	  - package: example.com/x
//	    ecosystem: go             # optional; see below
//	    version: v1.2.3           # optional; any version when absent
//	    reason: why this one is accepted
//
// An exception with an ecosystem covers the package in that ecosystem only.
// One without covers the name while a single ecosystem among the dependencies
// has it; when two do (an npm foo and a PyPI foo), it covers neither, because
// it cannot say which one was meant.
//
// deny wins over review, review over allow. A licence that is not found, or is
// not an SPDX expression GraphLume recognises, is never silently allowed: it
// needs review.
type Policy struct {
	Allow      []string    `yaml:"allow"`
	Deny       []string    `yaml:"deny"`
	Review     []string    `yaml:"review"`
	Exceptions []Exception `yaml:"exceptions"`
}

// Exception accepts one package whatever its licence says.
type Exception struct {
	Package   string `yaml:"package"`
	Ecosystem string `yaml:"ecosystem"`
	Version   string `yaml:"version"`
	Reason    string `yaml:"reason"`
}

// Verdict is the gate's decision for one dependency.
type Verdict string

const (
	VerdictAllowed  Verdict = "allowed"
	VerdictExcepted Verdict = "excepted"
	VerdictReview   Verdict = "review"
	VerdictDenied   Verdict = "denied"
)

func (v Verdict) rank() int {
	switch v {
	case VerdictDenied:
		return 3
	case VerdictReview:
		return 2
	case VerdictExcepted:
		return 1
	}
	return 0
}

// Finding is one dependency's verdict and the sentence that explains it.
type Finding struct {
	Name      string  `json:"name"`
	Version   string  `json:"version,omitempty"`
	Ecosystem string  `json:"ecosystem"`
	License   string  `json:"license"`
	Verdict   Verdict `json:"verdict"`
	Reason    string  `json:"reason"`
}

// ParsePolicy reads a policy. An unknown key, an id GraphLume cannot read and
// an exception without a reason are errors: a typo must not become an empty
// policy that allows everything.
func ParsePolicy(data []byte) (*Policy, error) {
	var p Policy
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("licence policy: %w", err)
	}
	for _, list := range []struct {
		name string
		ids  []string
	}{{"allow", p.Allow}, {"deny", p.Deny}, {"review", p.Review}} {
		for _, id := range list.ids {
			if NormalizeExpression(id) == "" || strings.ContainsAny(id, " ()") {
				return nil, fmt.Errorf("licence policy: %s: %q is not a recognised SPDX licence id", list.name, id)
			}
		}
	}
	for _, e := range p.Exceptions {
		if strings.TrimSpace(e.Package) == "" {
			return nil, errors.New("licence policy: an exception needs a package")
		}
		if strings.TrimSpace(e.Reason) == "" {
			return nil, fmt.Errorf("licence policy: the exception for %s needs a reason", e.Package)
		}
	}
	return &p, nil
}

// Evaluate gives every dependency a verdict. found[i] is the licence of deps[i].
func (p *Policy) Evaluate(deps []Dependency, found []Result) []Finding {
	allow, deny, review := idSet(p.Allow), idSet(p.Deny), idSet(p.Review)
	ecosystems := map[string]map[string]bool{}
	for _, d := range deps {
		if ecosystems[d.Name] == nil {
			ecosystems[d.Name] = map[string]bool{}
		}
		ecosystems[d.Name][strings.ToLower(d.Ecosystem)] = true
	}
	out := make([]Finding, 0, len(deps))
	for i, d := range deps {
		e, ambiguous := p.exception(d, len(ecosystems[d.Name]) > 1)
		f := judge(d, found[i], e, allow, deny, review)
		if ambiguous && f.Verdict != VerdictAllowed {
			f.Reason += fmt.Sprintf("; the exception for %s names no ecosystem and more than one ecosystem has that name, so it is not applied (add ecosystem: %s to it)", d.Name, d.Ecosystem)
		}
		out = append(out, f)
	}
	return out
}

// judge is one dependency's verdict: its exception when one applies (e), else
// its licence against the lists.
func judge(d Dependency, r Result, e *Exception, allow, deny, review map[string]bool) Finding {
	f := Finding{Name: d.Name, Version: d.Version, Ecosystem: d.Ecosystem, License: r.License}
	if e != nil {
		f.Verdict, f.Reason = VerdictExcepted, "exception: "+e.Reason
		return f
	}
	expr := NormalizeExpression(r.License)
	if expr == "" || strings.EqualFold(r.License, "unknown") {
		f.Verdict = VerdictReview
		f.Reason = "licence unknown, a person must decide"
		if r.Reason != "" {
			f.Reason += " (" + r.Reason + ")"
		} else if r.Declared != "" {
			f.Reason += " (declared as " + r.Declared + ")"
		}
		return f
	}
	toks := strings.Fields(strings.ReplaceAll(strings.ReplaceAll(expr, "(", " ( "), ")", " ) "))
	ev := exprEval{toks: toks, allow: allow, deny: deny, review: review}
	f.Verdict, f.Reason = ev.parseOr()
	if f.Verdict == VerdictAllowed {
		f.Reason = "on the allow list"
		if len(allow) == 0 {
			f.Reason = "no rule against it"
		}
	}
	return f
}

// HasFailures reports whether any finding stops the gate: a denied licence, or
// one that still needs a decision.
func HasFailures(fs []Finding) bool {
	for _, f := range fs {
		if f.Verdict == VerdictDenied || f.Verdict == VerdictReview {
			return true
		}
	}
	return false
}

// exception is the exception that covers d, if any. shared is true when more
// than one ecosystem among the dependencies has d's name; an exception that
// names no ecosystem then covers none of them, and ambiguous reports that one
// was passed over for that reason.
func (p *Policy) exception(d Dependency, shared bool) (match *Exception, ambiguous bool) {
	for i := range p.Exceptions {
		e := &p.Exceptions[i]
		if e.Package != d.Name || (e.Version != "" && e.Version != d.Version) {
			continue
		}
		switch {
		case e.Ecosystem != "":
			if strings.EqualFold(e.Ecosystem, d.Ecosystem) {
				return e, false
			}
		case shared:
			ambiguous = true
		default:
			return e, false
		}
	}
	return nil, ambiguous
}

func idSet(ids []string) map[string]bool {
	m := map[string]bool{}
	for _, id := range ids {
		m[strings.ToLower(NormalizeExpression(id))] = true
	}
	return m
}

// exprEval walks a normalised SPDX expression. AND takes the worse verdict of
// its sides (the project must satisfy both), OR the better (the project may
// choose the side it can accept).
type exprEval struct {
	toks                []string
	pos                 int
	allow, deny, review map[string]bool
}

func (e *exprEval) peek() string {
	if e.pos < len(e.toks) {
		return e.toks[e.pos]
	}
	return ""
}

func (e *exprEval) parseOr() (Verdict, string) {
	v, why := e.parseAnd()
	for e.peek() == "OR" {
		e.pos++
		v2, why2 := e.parseAnd()
		if v2.rank() < v.rank() {
			v, why = v2, why2
		}
	}
	return v, why
}

func (e *exprEval) parseAnd() (Verdict, string) {
	v, why := e.parseAtom()
	for e.peek() == "AND" {
		e.pos++
		v2, why2 := e.parseAtom()
		if v2.rank() > v.rank() {
			v, why = v2, why2
		}
	}
	return v, why
}

func (e *exprEval) parseAtom() (Verdict, string) {
	tok := e.peek()
	e.pos++
	if tok == "(" {
		v, why := e.parseOr()
		if e.peek() == ")" {
			e.pos++
		}
		return v, why
	}
	id := tok
	if e.peek() == "WITH" {
		e.pos += 2
	}
	key := strings.ToLower(id)
	switch {
	case e.deny[key]:
		return VerdictDenied, id + " is on the deny list"
	case e.review[key]:
		return VerdictReview, id + " is on the review list"
	case len(e.allow) > 0 && !e.allow[key]:
		return VerdictDenied, id + " is not on the allow list"
	}
	return VerdictAllowed, ""
}
