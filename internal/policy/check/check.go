// Package check evaluates a repository's policy: block against an index and a
// git diff.
//
// It is the evaluation half of policy-as-code; the declarative half (types and
// validation) is internal/policy. Everything the rules need from the outside
// world arrives through Env as plain data or a function, so the package never
// opens a database, runs git or reads the estate itself, and every rule is
// tested against a real indexed repository by the CLI tests and against small
// hand-built inputs here.
//
// # What a violation is allowed to claim
//
// Each violation carries its evidence (file and line where the index has one)
// and the confidence of the weakest fact behind it. A rule that cannot prove
// what its name says states the weaker claim it CAN prove: see no_new_cycles.
package check

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/capability/architecture"
	"github.com/sutrakam/graphlume/internal/capability/deprecated"
	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/engine"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/policy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Evidence is one place that supports a violation.
type Evidence struct {
	Path   string `json:"path,omitempty"`
	Line   int    `json:"line,omitempty"`
	Detail string `json:"detail"`
}

// Violation is one broken rule.
type Violation struct {
	// Rule is the rule type (the YAML key), RuleID its stable SARIF id.
	Rule     string          `json:"rule"`
	RuleID   string          `json:"rule_id"`
	Severity policy.Severity `json:"severity"`
	Message  string          `json:"message"`
	// Path and Line locate the violation when the index knows where it is,
	// in repository-relative form. Empty for a violation about the change as
	// a whole, such as a blast radius.
	Path       string     `json:"path,omitempty"`
	Line       int        `json:"line,omitempty"`
	Confidence string     `json:"confidence,omitempty"`
	Evidence   []Evidence `json:"evidence,omitempty"`
}

// Result is everything one evaluation produced.
type Result struct {
	// Evaluated lists the rule types that ran, so an empty violation list is
	// distinguishable from a check that checked nothing.
	Evaluated  []string    `json:"evaluated"`
	Violations []Violation `json:"violations"`
	// Notes are limits on the answer that are not violations: a member that
	// could not be read, a cycle list that was cut. They are printed with the
	// result because a pass that hid them would claim more than was checked.
	Notes []string `json:"notes,omitempty"`
	// ChangedFiles are the diff's paths in repository form, kept so a report
	// can anchor a whole-change violation to something real.
	ChangedFiles []string `json:"changed_files,omitempty"`
	BaseRev      string   `json:"base_rev,omitempty"`
	HeadRev      string   `json:"head_rev,omitempty"`
}

// Count returns how many violations have the given severity.
func (r Result) Count(s policy.Severity) int {
	n := 0
	for _, v := range r.Violations {
		if v.Severity == s {
			n++
		}
	}
	return n
}

// Failed reports whether any error-severity violation exists. Warnings never
// fail a check.
func (r Result) Failed() bool { return r.Count(policy.SeverityError) > 0 }

// Registry is the index read surface the cycle rule needs.
type Registry interface {
	architecture.Registry
	deprecated.Registry
}

// Env is what Evaluate needs from its caller.
type Env struct {
	Policy policy.Policy
	// Root is the repository root. The estate path is resolved against it.
	Root string

	Reg   Registry
	RunID int64

	// Diff returns the diff report computed with the given confidence floor.
	// A function, not a value, because max_blast_radius may ask for a lower
	// floor than the default, and the caller knows how to run the analysis
	// (and can hand back one it already has when the floors agree).
	Diff func(ctx context.Context, floor model.Confidence) (impact.DiffReport, error)

	// Arch returns the architecture report, or architecture.ErrNoModel.
	Arch func(ctx context.Context) (architecture.Report, error)

	// Contracts compares the estate at the verified absolute path.
	Contracts func(ctx context.Context, estatePath string) (*multirepo.ContractReport, error)

	// LocalIndex is this repository's own index path, so a contract finding
	// whose call sits in this repository can be given a file location, and one
	// in another repository is not given a path that would point at the wrong
	// file here.
	LocalIndex string

	// Log receives debug lines about how the evaluation read the index (the
	// dependency summaries, or every edge). Nil: slog.Default().
	Log *slog.Logger
}

// Evaluate runs every configured rule. A rule that cannot run returns an
// error rather than a pass: a check that silently skipped itself would be
// worse than no check.
func Evaluate(ctx context.Context, env Env) (Result, error) {
	res := Result{Violations: []Violation{}}
	p := env.Policy

	var diff *impact.DiffReport
	getDiff := func(floor model.Confidence) (impact.DiffReport, error) {
		d, err := env.Diff(ctx, floor)
		if err != nil {
			return d, err
		}
		if diff == nil {
			cp := d
			diff = &cp
			res.BaseRev, res.HeadRev = d.BaseRev, d.HeadRev
			res.ChangedFiles = changedRepoSpace(d)
		}
		return d, nil
	}

	if r := p.MaxBlastRadius; r != nil {
		floor := impact.DefaultMinConfidence
		if r.MinConfidence != "" {
			floor = model.Confidence(r.MinConfidence)
		}
		d, err := getDiff(floor)
		if err != nil {
			return res, fmt.Errorf("max_blast_radius: %w", err)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleMaxBlastRadius)
		vs := blastRadius(*r, d, floor)
		if floor == model.ConfidenceLow && len(vs) > 0 {
			// The report read at low holds every dependant, so the count at
			// medium is the same report filtered.
			vs = standDownOnLow(vs, blastRadius(*r, d, model.ConfidenceMedium), blastKey)
		}
		res.Violations = append(res.Violations, vs...)
	}

	// The architecture and contracts rules read an index through their
	// callbacks. They run here, before the whole-graph rules open their read
	// transaction: an in-memory index has one connection, and a callback
	// reading it while the transaction holds it would wait forever. Their
	// results are reported below in rule order, as if they had run there.
	var archRep architecture.Report
	var archErr error
	if p.Architecture != nil {
		archRep, archErr = env.Arch(ctx)
	}
	var conVs []Violation
	var conNotes []string
	var conErr error
	if r := p.Contracts; r != nil {
		conVs, conNotes, conErr = contracts(ctx, env, *r)
	}

	// no_new_deprecated_callers reads the index through the registry, so like
	// the two above it runs before the whole-graph read transaction opens.
	var depVs []Violation
	var depErr error
	if r := p.NoNewDeprecatedCallers; r != nil {
		d, err := getDiff(impact.DefaultMinConfidence)
		if err != nil {
			return res, fmt.Errorf("no_new_deprecated_callers: %w", err)
		}
		depVs, depErr = deprecatedCallers(ctx, env, *r, d)
	}

	// The whole-graph rules read the index through one source, which chooses
	// once between the dependency summaries and every edge (graphSource).
	gs := newGraphSource(ctx, env.Reg, env.RunID, env.Log)
	defer gs.close()

	if r := p.NoNewCycles; r != nil {
		// The cycle rule needs the changed files, which only the diff holds,
		// but not any particular floor: the default is fine.
		d, err := getDiff(impact.DefaultMinConfidence)
		if err != nil {
			return res, fmt.Errorf("no_new_cycles: %w", err)
		}
		vs, notes, err := cycles(ctx, gs, *r, d)
		if err != nil {
			return res, fmt.Errorf("no_new_cycles: %w", err)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleNoNewCycles)
		res.Violations = append(res.Violations, vs...)
		res.Notes = append(res.Notes, notes...)
	}

	if r := p.Architecture; r != nil {
		if archErr != nil {
			return res, fmt.Errorf("architecture: %w", archErr)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleArchitecture)
		res.Violations = append(res.Violations, archViolations(*r, archRep)...)
	}

	if p.Contracts != nil {
		if conErr != nil {
			return res, fmt.Errorf("contracts: %w", conErr)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleContracts)
		res.Violations = append(res.Violations, conVs...)
		res.Notes = append(res.Notes, conNotes...)
	}

	if r := p.MaxOutDegree; r != nil {
		if err := gs.ready(); err != nil {
			return res, fmt.Errorf("max_out_degree: %w", err)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleMaxOutDegree)
		vs, err := gs.maxOutDegree(*r)
		if err != nil {
			return res, fmt.Errorf("max_out_degree: %w", err)
		}
		if r.MinConfidence == string(model.ConfidenceLow) && len(vs) > 0 {
			atMedium := *r
			atMedium.MinConfidence = string(model.ConfidenceMedium)
			firm, err := gs.maxOutDegree(atMedium)
			if err != nil {
				return res, fmt.Errorf("max_out_degree: %w", err)
			}
			vs = standDownOnLow(vs, firm, fanoutKey)
		}
		res.Violations = append(res.Violations, vs...)
	}

	if len(p.ForbidEdge) > 0 {
		if err := gs.ready(); err != nil {
			return res, fmt.Errorf("forbid_edge: %w", err)
		}
		vs, notes, err := gs.forbidEdges(p.ForbidEdge)
		if err != nil {
			return res, fmt.Errorf("forbid_edge: %w", err)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleForbidEdge)
		res.Violations = append(res.Violations, vs...)
		res.Notes = append(res.Notes, notes...)
	}

	if r := p.Acyclic; r != nil {
		if err := gs.ready(); err != nil {
			return res, fmt.Errorf("acyclic_packages: %w", err)
		}
		vs, notes, err := gs.acyclicPackages(*r)
		if err != nil {
			return res, fmt.Errorf("acyclic_packages: %w", err)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleAcyclic)
		res.Violations = append(res.Violations, vs...)
		res.Notes = append(res.Notes, notes...)
	}

	if p.NoNewDeprecatedCallers != nil {
		if depErr != nil {
			return res, fmt.Errorf("no_new_deprecated_callers: %w", depErr)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleNoNewDeprecatedCallers)
		res.Violations = append(res.Violations, depVs...)
	}

	neverFailOnLow(res.Violations)
	sort.SliceStable(res.Violations, func(i, j int) bool {
		// Errors first, so the ones that fail the build are read first; the
		// sort is stable, so rule order and each rule's own order survive.
		return res.Violations[i].Severity == policy.SeverityError && res.Violations[j].Severity != policy.SeverityError
	})
	return res, nil
}

// lowEdgeNote is what a violation says when it is reported and does not fail.
const lowEdgeNote = " (low confidence: reported, does not fail)"

// neverFailOnLow holds the gate's invariant for every rule: a violation that
// rests on a `low` edge is a guess the index itself would not act on, so it
// is reported as a warning, whatever severity the rule has and whatever
// min_confidence it asked for. min_confidence: low still decides what is
// reported; it cannot make a guess fail a build. The two counting rules are
// handled where they run (standDownOnLow): their Confidence is the floor they
// counted at, not that of an edge they rest on.
func neverFailOnLow(vs []Violation) {
	for i := range vs {
		v := &vs[i]
		if v.Severity != policy.SeverityError || v.Confidence != string(model.ConfidenceLow) ||
			v.Rule == policy.RuleMaxOutDegree || v.Rule == policy.RuleMaxBlastRadius {
			continue
		}
		v.Severity = policy.SeverityWarning
		v.Message += lowEdgeNote
	}
}

// standDownOnLow is neverFailOnLow for a rule that counts edges. counted are
// its violations with `low` edges counted, firm the ones that hold with
// medium or better alone. A bound that is exceeded only when guesses are
// counted is reported as a warning and says so.
func standDownOnLow(counted, firm []Violation, key func(Violation) string) []Violation {
	holds := make(map[string]bool, len(firm))
	for _, v := range firm {
		holds[key(v)] = true
	}
	for i := range counted {
		v := &counted[i]
		if v.Severity != policy.SeverityError || holds[key(*v)] {
			continue
		}
		v.Severity = policy.SeverityWarning
		v.Message += " (over the bound only when low-confidence edges are counted: reported, does not fail)"
	}
	return counted
}

// fanoutKey names the definition a max_out_degree violation is about: its
// place, and its name as the message leads with it.
func fanoutKey(v Violation) string {
	name, _, _ := strings.Cut(v.Message, " has ")
	return fmt.Sprintf("%s:%d:%s", v.Path, v.Line, name)
}

// blastKey tells the two bounds of max_blast_radius apart.
func blastKey(v Violation) string {
	if strings.Contains(v.Message, " symbols at risk") {
		return "symbols"
	}
	return "files"
}

// archViolations turns architecture findings into policy violations at the
// rule's severity. The architecture block's own per-rule severity (high,
// medium, low) is kept in the message, because the policy severity decides
// whether the build fails and the rule's severity still tells a reader how
// much the rule's author cared.
//
// A violation resting on an edge (or, for a data rule, a path) below the floor
// is reported as a warning: see [archFloor].
func archViolations(r policy.ArchRule, rep architecture.Report) []Violation {
	sev := r.Severity.Or()
	floor := archFloor(r)
	id := policy.RuleID(policy.RuleArchitecture)
	var out []Violation
	for _, v := range rep.Violations {
		rule := v.RuleID
		if rule == "" {
			rule = "(unnamed rule)"
		}
		vsev, note := belowFloor(sev, floor, v.Confidence)
		out = append(out, Violation{
			Rule: policy.RuleArchitecture, RuleID: id, Severity: vsev,
			Message: fmt.Sprintf("architecture rule %s (%s, %s): %s -> %s, %s %s %s",
				rule, v.Severity, v.Verdict, v.From, v.To, v.FromName, v.Kind, v.ToName) + note,
			Path: v.FilePath, Line: v.Line, Confidence: v.Confidence,
			Evidence: []Evidence{{Path: v.FilePath, Line: v.Line, Detail: orDefault(v.Detail, v.Kind+" edge")}},
		})
	}
	for _, v := range rep.DataViolations {
		// A data path is only as believed as its weakest hop, which is what
		// Path.Confidence records, so the floor applies to it as to an edge.
		vsev, note := belowFloor(sev, floor, v.Path.Confidence)
		out2 := Violation{
			Rule: policy.RuleArchitecture, RuleID: id, Severity: vsev,
			Message:    "architecture data rule " + v.String() + note,
			Confidence: v.Path.Confidence,
		}
		for _, s := range v.Path.Steps {
			if s.FilePath != "" {
				out2.Path, out2.Line = s.FilePath, s.Line
				break
			}
		}
		out = append(out, out2)
	}
	return out
}

// archFloor is the weakest confidence an architecture violation may rest on
// and still carry the rule's severity. With engine.edge_correctness on it is
// the rule's min_confidence (default high for an error rule); with it off it
// is medium. Either way it is never below medium: a policy never fails on a
// `low` edge, which is a guess the index itself would not act on.
// Empty means no floor, which only a warning rule without min_confidence has
// (with the switch on): nothing it reports can fail the check anyway.
func archFloor(r policy.ArchRule) model.Confidence {
	if !engine.EdgeCorrectness() {
		return model.ConfidenceMedium
	}
	f := model.Confidence(r.Floor())
	if f != "" && f.Rank() < model.ConfidenceMedium.Rank() {
		f = model.ConfidenceMedium
	}
	return f
}

// belowFloor is the severity a violation at confidence conf carries under a
// rule of severity sev: sev itself, or a warning with a note saying why when
// conf is below floor. An empty confidence is unknown, not low, and keeps sev.
func belowFloor(sev policy.Severity, floor model.Confidence, conf string) (policy.Severity, string) {
	if floor == "" || conf == "" || model.Confidence(conf).AtLeast(floor) {
		return sev, ""
	}
	if !engine.EdgeCorrectness() {
		return policy.SeverityWarning, fmt.Sprintf(" (%s confidence, below %s: reported, does not fail)", conf, floor)
	}
	return policy.SeverityWarning, fmt.Sprintf(" (below min_confidence %s: reported, does not fail)", floor)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
