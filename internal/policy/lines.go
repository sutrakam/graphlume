package policy

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/arch"
)

// RuleLine is one configured rule stated in a line, for a reader who will
// not open .graphlume.yml: an agent's project brief, or a plan for a change.
type RuleLine struct {
	// Rule is the rule type, its YAML key.
	Rule string `json:"rule"`
	// Line says what the rule enforces, with its severity.
	Line string `json:"line"`
	// Severity is the rule's severity after the default.
	Severity Severity `json:"severity"`

	// governs reports whether the rule constrains a file. Nil means the rule
	// is about the repository as a whole and governs every file.
	governs func(file string) bool
}

// Lines states every configured rule in a line, in catalogue order, with
// forbid_edge entries in the order they are declared. A repository with no
// policy block gets none.
func (p Policy) Lines() []RuleLine {
	var out []RuleLine
	add := func(rule string, sev Severity, governs func(string) bool, format string, args ...any) {
		sev = sev.Or()
		out = append(out, RuleLine{
			Rule:     rule,
			Line:     fmt.Sprintf(format, args...) + " (" + string(sev) + ")",
			Severity: sev,
			governs:  governs,
		})
	}
	if r := p.MaxBlastRadius; r != nil {
		var bounds []string
		if r.Symbols != nil {
			bounds = append(bounds, fmt.Sprintf("%d symbols", *r.Symbols))
		}
		if r.Files != nil {
			bounds = append(bounds, fmt.Sprintf("%d files", *r.Files))
		}
		add(RuleMaxBlastRadius, r.Severity, nil,
			"max_blast_radius: a change may put at most %s at risk, counting dependants at %s or above",
			orNothing(strings.Join(bounds, " and ")), floorName(r.MinConfidence))
	}
	if r := p.NoNewCycles; r != nil {
		level := r.Level
		if level == "" {
			level = LevelPackage
		}
		add(RuleNoNewCycles, r.Severity, nil,
			"no_new_cycles: a change may not add a %s-level dependency cycle", level)
	}
	if r := p.Architecture; r != nil {
		add(RuleArchitecture, r.Severity, nil,
			"architecture: every violation of the architecture block's rules counts")
	}
	if r := p.Contracts; r != nil {
		failOn := r.FailOn
		if len(failOn) == 0 {
			failOn = DefaultContractFailOn
		}
		add(RuleContracts, r.Severity, nil,
			"contracts: HTTP calls and routes across the estate must agree (fails on %s)", strings.Join(failOn, ", "))
	}
	if r := p.MaxOutDegree; r != nil {
		scope := r.Scope
		add(RuleMaxOutDegree, r.Severity, func(f string) bool { return InScope(scope, f) },
			"max_out_degree: a definition in %s may depend on at most %d others, counting edges at %s or above",
			scopeName(scope), r.Limit, floorName(r.MinConfidence))
	}
	for _, r := range p.ForbidEdge {
		from, to := r.From, r.To
		label := ""
		if r.Name != "" {
			label = " \"" + r.Name + "\""
		}
		kinds := "dependency"
		if len(r.Kinds) > 0 {
			kinds = strings.Join(SortedKinds(r.Kinds), "/") + " dependency"
		}
		add(RuleForbidEdge, r.Severity, func(f string) bool { return arch.MatchPath(from, f) || arch.MatchPath(to, f) },
			"forbid_edge%s: no %s from %s to %s, counting edges at %s or above",
			label, kinds, from, to, floorName(r.MinConfidence))
	}
	if r := p.Acyclic; r != nil {
		scope := r.Scope
		add(RuleAcyclic, r.Severity, func(f string) bool { return InScope(scope, path.Dir(f)) },
			"acyclic_packages: no dependency cycle between packages in %s, counting edges at %s or above",
			scopeName(scope), floorName(r.MinConfidence))
	}
	return out
}

// Governing is Lines narrowed to the rules that constrain file, a path
// relative to the repository root: every rule about the repository as a
// whole, and each scoped rule whose scope, from or to covers it.
func (p Policy) Governing(file string) []RuleLine {
	file = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(file)), "./")
	var out []RuleLine
	for _, l := range p.Lines() {
		if l.governs == nil || l.governs(file) {
			out = append(out, l)
		}
	}
	return out
}

// InScope reports whether p is matched by scope: a glob when it holds one,
// else a directory matched by whole segments (internal/api never covers
// internal/apikeys). An empty scope covers everything.
func InScope(scope, p string) bool {
	scope = strings.TrimSuffix(filepath.ToSlash(strings.TrimSpace(scope)), "/")
	switch {
	case scope == "" || scope == ".":
		return true
	case strings.ContainsAny(scope, "*?"):
		return arch.MatchPath(scope, p)
	}
	return p == scope || strings.HasPrefix(p, scope+"/")
}

func scopeName(scope string) string {
	if s := strings.TrimSpace(scope); s != "" && s != "." {
		return s
	}
	return "the whole repository"
}

func floorName(c string) string {
	if c == "" {
		return "medium"
	}
	return c
}

func orNothing(s string) string {
	if s == "" {
		return "no bound"
	}
	return s
}
