// Package policy is the declarative half of policy-as-code: the `policy:`
// block of .graphlume.yml, its validation, and the catalogue of rule types.
//
// Evaluation lives in internal/policy/check. The split exists because the
// repository config is decoded by internal/config, which internal/multirepo
// already imports; a config package that imported the evaluator (which needs
// multirepo for the contract rule) would be an import cycle. Keeping only data
// and validation here lets config depend on this package the same way it
// depends on internal/arch.
//
// # Why this is safe in untrusted config
//
// .graphlume.yml comes from the repository, so everything in it is attacker
// supplied when you clone someone else's code. The policy block can only ADD
// checks: every field is a number, an enum, or a repository-relative path that
// Validate keeps lexically inside the repository (and check re-verifies after
// resolving symlinks). Nothing here names a command, a URL or a file to write,
// so the worst a hostile policy can do is make `policy check` fail, which is
// the one thing a policy is for.
package policy

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/arch"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Severity says whether a violation fails the check.
type Severity string

const (
	// SeverityError violations make `policy check` exit 2.
	SeverityError Severity = "error"
	// SeverityWarning violations are reported and never change the exit code,
	// so a team can introduce a rule before it is enforced.
	SeverityWarning Severity = "warning"
)

// Or returns s, or SeverityError when s is unset. Error is the default because
// a rule somebody wrote is a rule they expect to hold; a quiet default would
// make the first rule they add look enforced while enforcing nothing.
func (s Severity) Or() Severity {
	if s == "" {
		return SeverityError
	}
	return s
}

// Rule type names, which are also the YAML keys.
const (
	RuleMaxBlastRadius = "max_blast_radius"
	RuleNoNewCycles    = "no_new_cycles"
	RuleArchitecture   = "architecture"
	RuleContracts      = "contracts"
	RuleMaxOutDegree   = "max_out_degree"
	RuleForbidEdge     = "forbid_edge"
	RuleAcyclic        = "acyclic_packages"

	// RuleNoNewDeprecatedCallers fails on a call to a definition its author marked
	// deprecated, written in a changed file.
	RuleNoNewDeprecatedCallers = "no_new_deprecated_callers"
)

// MaxRulesPerList bounds the entries of a list-valued rule (forbid_edge):
// each is evaluated against every edge of the index.
const MaxRulesPerList = 64

// Cycle levels for no_new_cycles.
const (
	LevelPackage = "package"
	LevelFile    = "file"
)

// Contract kinds, spelled exactly as multirepo.ContractKind. They are repeated
// here, rather than imported, for the cycle reason in the package comment;
// check's tests assert they stay equal to multirepo's constants.
var ContractKinds = []string{
	"method_mismatch", "path_variable_mismatch", "no_matching_route", "base_path_unverified",
}

// DefaultContractFailOn is what `contracts` fails on when fail_on is omitted:
// the two kinds that have a route on the other side, because those are the
// findings a reader can verify by opening two files. no_matching_route and
// base_path_unverified are far more often a client of something outside the
// estate than a bug, and have to be asked for.
var DefaultContractFailOn = []string{"method_mismatch", "path_variable_mismatch"}

// Policy is the `policy:` block. A nil rule is a rule that is not checked.
type Policy struct {
	MaxBlastRadius *MaxBlastRadius `yaml:"max_blast_radius" json:"max_blast_radius,omitempty"`
	NoNewCycles    *NoNewCycles    `yaml:"no_new_cycles" json:"no_new_cycles,omitempty"`
	Architecture   *ArchRule       `yaml:"architecture" json:"architecture,omitempty"`
	Contracts      *Contracts      `yaml:"contracts" json:"contracts,omitempty"`
	MaxOutDegree   *MaxOutDegree   `yaml:"max_out_degree" json:"max_out_degree,omitempty"`
	// ForbidEdge is a list: each entry forbids one kind of dependency.
	ForbidEdge []ForbidEdge     `yaml:"forbid_edge" json:"forbid_edge,omitempty"`
	Acyclic    *AcyclicPackages `yaml:"acyclic_packages" json:"acyclic_packages,omitempty"`
	// NoNewDeprecatedCallers fails when a changed file reaches a deprecated definition.
	NoNewDeprecatedCallers *NoNewDeprecatedCallers `yaml:"no_new_deprecated_callers" json:"no_new_deprecated_callers,omitempty"`
}

// NoNewDeprecatedCallers fails on every dependency from a changed file to a
// definition marked deprecated (Go `Deprecated:`, `@Deprecated`, `@deprecated`,
// `[Obsolete]`, `#[deprecated]`, `warnings.deprecated`). It works at file
// granularity, like no_new_cycles: a deprecated call already present in a file
// the change touches is reported too, since only one index exists.
type NoNewDeprecatedCallers struct {
	// Scope limits the calling files considered to those matching this glob, or
	// under this directory. Default: every file.
	Scope         string   `yaml:"scope" json:"scope,omitempty"`
	MinConfidence string   `yaml:"min_confidence" json:"min_confidence,omitempty"`
	Severity      Severity `yaml:"severity" json:"severity,omitempty"`
}

// ForbidEdge fails when a dependency runs from a file matching From to a
// file matching To. From and To are globs in the architecture block's
// dialect (`**` spans directories, `*` does not).
type ForbidEdge struct {
	// Name labels the rule in messages; optional.
	Name string `yaml:"name" json:"name,omitempty"`
	From string `yaml:"from" json:"from"`
	To   string `yaml:"to" json:"to"`
	// ExceptFrom, when set, exempts edges whose source file matches it, so a
	// rule can name a package that is allowed to depend on the target (the
	// target's own files, for one). Optional.
	ExceptFrom string `yaml:"except_from" json:"except_from,omitempty"`
	// Kinds are the edge kinds that count (CALLS, IMPORTS, REFERENCES,
	// INSTANTIATES, EXTENDS, IMPLEMENTS). Default: all of them.
	Kinds []string `yaml:"kinds" json:"kinds,omitempty"`
	// MinConfidence is the weakest edge that counts: exact, high, medium or
	// low. Default medium: a low edge is a name match that may not exist.
	MinConfidence string   `yaml:"min_confidence" json:"min_confidence,omitempty"`
	Severity      Severity `yaml:"severity" json:"severity,omitempty"`
}

// AcyclicPackages fails on every dependency cycle between packages
// (directories) in the index, wherever it is: unlike no_new_cycles it does
// not need a diff.
type AcyclicPackages struct {
	// Scope limits the packages considered to those matching this glob, or
	// under this directory. Default: every package.
	Scope         string   `yaml:"scope" json:"scope,omitempty"`
	MinConfidence string   `yaml:"min_confidence" json:"min_confidence,omitempty"`
	Severity      Severity `yaml:"severity" json:"severity,omitempty"`
}

// DependencyKinds are the edge kinds that make one unit of code depend on
// another, and the only kinds max_out_degree, forbid_edge and
// acyclic_packages count. The rest (CONTAINS, DOCUMENTS, EXPOSES, READS,
// WRITES, TESTED_BY, ...) are structure, routes or data, not dependencies.
var DependencyKinds = model.DependencyKinds

// MaxOutDegree fails or warns when any symbol in Scope has more distinct
// outgoing dependencies than Limit.
type MaxOutDegree struct {
	Scope         string   `yaml:"scope" json:"scope,omitempty"`
	Limit         int      `yaml:"limit" json:"limit"`
	MinConfidence string   `yaml:"min_confidence" json:"min_confidence,omitempty"`
	Severity      Severity `yaml:"severity" json:"severity,omitempty"`
}

// MaxBlastRadius fails when a diff's impacted set exceeds a bound.
type MaxBlastRadius struct {
	// Symbols and Files are pointers so that an omitted bound ("do not check
	// this") is distinguishable from a bound of zero ("nothing may be
	// impacted"), which is a legitimate and strict policy.
	Symbols       *int     `yaml:"symbols" json:"symbols,omitempty"`
	Files         *int     `yaml:"files" json:"files,omitempty"`
	MinConfidence string   `yaml:"min_confidence" json:"min_confidence,omitempty"`
	Severity      Severity `yaml:"severity" json:"severity,omitempty"`
}

// NoNewCycles fails when a dependency cycle runs through the change.
type NoNewCycles struct {
	Level    string   `yaml:"level" json:"level,omitempty"`
	Severity Severity `yaml:"severity" json:"severity,omitempty"`
}

// ArchRule promotes the architecture: block's violations to policy
// violations at one severity.
type ArchRule struct {
	Severity Severity `yaml:"severity" json:"severity,omitempty"`
	// MinConfidence is the weakest edge a violation may rest on and still
	// carry Severity. Weaker ones are reported as warnings. Empty means high
	// when Severity is error, and no floor otherwise. Applies when
	// engine.edge_correctness is on.
	MinConfidence string `yaml:"min_confidence" json:"min_confidence,omitempty"`
}

// Floor is the effective MinConfidence.
func (r ArchRule) Floor() string {
	if r.MinConfidence != "" {
		return r.MinConfidence
	}
	if r.Severity.Or() == SeverityError {
		return "high"
	}
	return ""
}

// Contracts runs the cross-repository contract comparison.
type Contracts struct {
	// Estate is a repository-relative path to an estate file.
	Estate   string   `yaml:"estate" json:"estate,omitempty"`
	FailOn   []string `yaml:"fail_on" json:"fail_on,omitempty"`
	Severity Severity `yaml:"severity" json:"severity,omitempty"`
}

// Empty reports whether no rule is configured.
func (p Policy) Empty() bool {
	return p.MaxBlastRadius == nil && p.NoNewCycles == nil && p.Architecture == nil && p.Contracts == nil &&
		p.MaxOutDegree == nil && len(p.ForbidEdge) == 0 && p.Acyclic == nil && p.NoNewDeprecatedCallers == nil
}

// Configured lists the configured rule types in catalogue order.
func (p Policy) Configured() []string {
	var out []string
	if p.MaxBlastRadius != nil {
		out = append(out, RuleMaxBlastRadius)
	}
	if p.NoNewCycles != nil {
		out = append(out, RuleNoNewCycles)
	}
	if p.Architecture != nil {
		out = append(out, RuleArchitecture)
	}
	if p.Contracts != nil {
		out = append(out, RuleContracts)
	}
	if p.MaxOutDegree != nil {
		out = append(out, RuleMaxOutDegree)
	}
	if len(p.ForbidEdge) > 0 {
		out = append(out, RuleForbidEdge)
	}
	if p.Acyclic != nil {
		out = append(out, RuleAcyclic)
	}
	if p.NoNewDeprecatedCallers != nil {
		out = append(out, RuleNoNewDeprecatedCallers)
	}
	return out
}

// ValidationError carries every problem found in one policy block, so a user
// fixes the file once rather than once per run.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	if len(e.Problems) == 1 {
		return e.Problems[0]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d problems:", len(e.Problems))
	for _, p := range e.Problems {
		b.WriteString("\n  - ")
		b.WriteString(p)
	}
	return b.String()
}

// Validate reports every problem in the block, or nil. An empty policy is
// valid: policy checking is opt-in.
func (p Policy) Validate() error {
	var problems []string
	sev := func(rule string, s Severity) {
		switch s {
		case "", SeverityError, SeverityWarning:
		default:
			problems = append(problems, fmt.Sprintf("policy.%s.severity %q: want error or warning", rule, s))
		}
	}

	if r := p.MaxBlastRadius; r != nil {
		sev(RuleMaxBlastRadius, r.Severity)
		if r.Symbols == nil && r.Files == nil {
			problems = append(problems, "policy.max_blast_radius: set symbols, files or both; a rule with no bound checks nothing")
		}
		if r.Symbols != nil && *r.Symbols < 0 {
			problems = append(problems, fmt.Sprintf("policy.max_blast_radius.symbols %d: must be >= 0", *r.Symbols))
		}
		if r.Files != nil && *r.Files < 0 {
			problems = append(problems, fmt.Sprintf("policy.max_blast_radius.files %d: must be >= 0", *r.Files))
		}
		switch r.MinConfidence {
		case "", "high", "medium", "low":
		default:
			problems = append(problems, fmt.Sprintf("policy.max_blast_radius.min_confidence %q: want high, medium or low", r.MinConfidence))
		}
	}

	if r := p.NoNewCycles; r != nil {
		sev(RuleNoNewCycles, r.Severity)
		switch r.Level {
		case "", LevelPackage, LevelFile:
		default:
			problems = append(problems, fmt.Sprintf("policy.no_new_cycles.level %q: want package or file", r.Level))
		}
	}

	if r := p.Architecture; r != nil {
		sev(RuleArchitecture, r.Severity)
		problems = confidenceProblem(problems, "policy.architecture", r.MinConfidence)
	}

	if r := p.Contracts; r != nil {
		sev(RuleContracts, r.Severity)
		if msg := EstatePathProblem(r.Estate); msg != "" {
			problems = append(problems, "policy.contracts.estate "+fmt.Sprintf("%q", r.Estate)+": "+msg)
		}
		known := map[string]bool{}
		for _, k := range ContractKinds {
			known[k] = true
		}
		for i, k := range r.FailOn {
			if !known[k] {
				problems = append(problems, fmt.Sprintf("policy.contracts.fail_on[%d] %q: want one of %s", i, k, strings.Join(ContractKinds, ", ")))
			}
		}
	}

	if r := p.MaxOutDegree; r != nil {
		sev(RuleMaxOutDegree, r.Severity)
		if r.Limit <= 0 {
			problems = append(problems, fmt.Sprintf("policy.max_out_degree.limit %d: must be > 0", r.Limit))
		}
		switch r.MinConfidence {
		case "", "exact", "high", "medium", "low":
		default:
			problems = append(problems, fmt.Sprintf("policy.max_out_degree.min_confidence %q: want exact, high, medium or low", r.MinConfidence))
		}
	}

	if len(p.ForbidEdge) > MaxRulesPerList {
		problems = append(problems, fmt.Sprintf("policy.forbid_edge: %d entries, over the %d limit", len(p.ForbidEdge), MaxRulesPerList))
	}
	for i, r := range p.ForbidEdge {
		label := fmt.Sprintf("policy.forbid_edge[%d]", i)
		sev(RuleForbidEdge, r.Severity)
		for _, g := range []struct{ field, pattern string }{{"from", r.From}, {"to", r.To}, {"except_from", r.ExceptFrom}} {
			if g.pattern == "" && g.field == "except_from" {
				continue
			}
			if msg := arch.PatternProblem(g.pattern); msg != "" {
				problems = append(problems, fmt.Sprintf("%s.%s %q: %s", label, g.field, g.pattern, msg))
			}
		}
		for j, k := range r.Kinds {
			if !isDependencyKind(k) {
				problems = append(problems, fmt.Sprintf("%s.kinds[%d] %q: want one of %s", label, j, k, strings.Join(DependencyKinds, ", ")))
			}
		}
		problems = confidenceProblem(problems, label, r.MinConfidence)
	}

	if r := p.Acyclic; r != nil {
		sev(RuleAcyclic, r.Severity)
		if strings.TrimSpace(r.Scope) != "" {
			if msg := arch.PatternProblem(r.Scope); msg != "" {
				problems = append(problems, fmt.Sprintf("policy.acyclic_packages.scope %q: %s", r.Scope, msg))
			}
		}
		problems = confidenceProblem(problems, "policy.acyclic_packages", r.MinConfidence)
	}

	if r := p.NoNewDeprecatedCallers; r != nil {
		sev(RuleNoNewDeprecatedCallers, r.Severity)
		if strings.TrimSpace(r.Scope) != "" {
			if msg := arch.PatternProblem(r.Scope); msg != "" {
				problems = append(problems, fmt.Sprintf("policy.no_new_deprecated_callers.scope %q: %s", r.Scope, msg))
			}
		}
		problems = confidenceProblem(problems, "policy.no_new_deprecated_callers", r.MinConfidence)
	}

	if len(problems) == 0 {
		return nil
	}
	return &ValidationError{Problems: problems}
}

func isDependencyKind(k string) bool {
	for _, d := range DependencyKinds {
		if k == d {
			return true
		}
	}
	return false
}

// confidenceProblem checks a min_confidence on the repository's tier scale.
func confidenceProblem(problems []string, label, c string) []string {
	switch c {
	case "", "exact", "high", "medium", "low":
		return problems
	}
	return append(problems, fmt.Sprintf("%s.min_confidence %q: want exact, high, medium or low", label, c))
}

// EstatePathProblem returns why an estate path named by a repository's own
// config is unacceptable, or "". It is the rule for every estate path
// .graphlume.yml can name: policy.contracts.estate and the top-level estate:.
//
// The test is lexical because Validate has no filesystem to consult; check
// repeats it after resolving symlinks, which is the half a string cannot see.
// Both are needed: an untrusted config must not be able to aim the tool at
// ../../somewhere/else, nor at a symlink inside the repository that leads
// there.
func EstatePathProblem(p string) string {
	if strings.TrimSpace(p) == "" {
		return "is required; name the estate file, relative to the repository root"
	}
	slash := filepath.ToSlash(p)
	if filepath.IsAbs(p) || strings.HasPrefix(slash, "/") || filepath.VolumeName(p) != "" {
		return "must be relative to the repository root, not absolute"
	}
	clean := path.Clean(slash)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "escapes the repository root; a repository's config may only name files inside it"
	}
	if clean == "." {
		return "names the repository root, not a file"
	}
	return ""
}

// RuleInfo describes one rule type for `policy explain` and for SARIF.
type RuleInfo struct {
	// Name is the YAML key.
	Name string
	// ID is the stable SARIF rule id. It is part of the public surface: code
	// scanning dismissals and alerts are keyed on it, so it never changes.
	ID      string
	Summary string
	Example string
}

// Catalogue is every rule type, in the order they are evaluated and listed.
func Catalogue() []RuleInfo {
	return []RuleInfo{
		{
			Name: RuleMaxBlastRadius, ID: "graphlume.policy.max-blast-radius",
			Summary: "fails when the diff puts more symbols or files at risk than the bound, counting only dependants reached at or above min_confidence",
			Example: "max_blast_radius:\n  symbols: 200\n  files: 40\n  min_confidence: medium   # high | medium | low (default medium)",
		},
		{
			Name: RuleNoNewCycles, ID: "graphlume.policy.no-new-cycles",
			Summary: "fails when a dependency cycle contains an edge written in a changed file; a cycle that was already there and merely passes through changed code is reported too, since only one index exists",
			Example: "no_new_cycles:\n  level: package           # package (a directory) | file (default package)",
		},
		{
			Name: RuleArchitecture, ID: "graphlume.policy.architecture",
			Summary: "counts every violation of the architecture: block's rules as a policy violation at this severity",
			Example: "architecture:\n  severity: error          # error | warning",
		},
		{
			Name: RuleContracts, ID: "graphlume.policy.contracts",
			Summary: "compares this estate's HTTP calls with the routes its members declare and fails on the listed finding kinds",
			Example: "contracts:\n  estate: ci/estate.yml    # inside the repository\n  fail_on: [method_mismatch, path_variable_mismatch]",
		},
		{
			Name: RuleMaxOutDegree, ID: "graphlume.policy.max-out-degree",
			Summary: "fails when a definition in scope depends on more distinct definitions than the limit, counting dependency edges (calls, imports, references, instantiations, extends, implements) at or above min_confidence",
			Example: "max_out_degree:\n  scope: internal/service  # a directory or a glob\n  limit: 40\n  min_confidence: medium   # exact | high | medium | low (default medium)",
		},
		{
			Name: RuleForbidEdge, ID: "graphlume.policy.forbid-edge",
			Summary: "fails on every dependency from a file matching from to a file matching to, at the file and line of the dependency, counting edges at or above min_confidence",
			Example: "forbid_edge:\n  - name: handlers do not touch the store\n    from: internal/api/**\n    to: internal/store/**\n    kinds: [CALLS, IMPORTS]  # default: every dependency kind\n    min_confidence: high     # exact | high | medium | low (default medium)",
		},
		{
			Name: RuleAcyclic, ID: "graphlume.policy.acyclic-packages",
			Summary: "fails on every dependency cycle between packages (directories) in the index, one violation per cycle with its path, whether or not the change touches it",
			Example: "acyclic_packages:\n  scope: internal/**       # default: every package\n  min_confidence: medium   # exact | high | medium | low (default medium)",
		},
		{
			Name: RuleNoNewDeprecatedCallers, ID: "graphlume.policy.no-new-deprecated-callers",
			Summary: "fails on every dependency from a changed file to a definition its author marked deprecated, at the file and line of the call, counting edges at or above min_confidence; a deprecated call already in a changed file is reported too, since only one index exists",
			Example: "no_new_deprecated_callers:\n  scope: internal/**       # calling files; default: every file\n  min_confidence: medium   # exact | high | medium | low (default medium)",
		},
	}
}

// RuleID returns the SARIF id of a rule type, or "" for an unknown one.
func RuleID(name string) string {
	for _, r := range Catalogue() {
		if r.Name == name {
			return r.ID
		}
	}
	return ""
}

// SortedKinds returns kinds sorted and de-duplicated, for stable output.
func SortedKinds(kinds []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(kinds))
	for _, k := range kinds {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
