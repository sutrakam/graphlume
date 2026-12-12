package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/analyze"
	"github.com/satyendrakumarsingh/graphlume/internal/analyze/db"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/dryrun"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	policycheck "github.com/satyendrakumarsingh/graphlume/internal/policy/check"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/verify"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The diff checks' ports, over git, the disk, the parser and the index.

const (
	// verifyMaxFileBytes bounds one side of one file; the indexer skips
	// larger files anyway.
	verifyMaxFileBytes = 8 << 20
	// verifyMaxContentFiles bounds how many changed files are read. Past it a
	// file's sides are left unread, which every check reports as unknown.
	verifyMaxContentFiles = 2000
)

// readChangeSet returns both sides of every changed file under root.
//
// explicit, when non-nil, is the change set the caller named; otherwise it is
// the working tree against base (HEAD when base is empty), read from git.
// The before side comes from base, the after side from the disk. A side that
// cannot be read is left unread: unknown, never empty.
func readChangeSet(ctx stdctx.Context, root, base string, explicit []string) ([]verify.FileChange, error) {
	rev := base
	if rev == "" {
		rev = "HEAD"
	}
	var changes []verify.FileChange
	if explicit != nil {
		for _, p := range explicit {
			changes = append(changes, verify.FileChange{Path: p, Status: verify.ChangeModified})
		}
	} else {
		entries, err := acquiregit.ChangedPaths(ctx, root, base)
		if err != nil {
			return nil, fmt.Errorf("verify: read the change set from git (pass --changed outside a git repository): %w", err)
		}
		for _, e := range entries {
			changes = append(changes, verify.FileChange{Path: e.Path, OldPath: e.OrigPath, Status: changeStatus(e)})
		}
	}
	if len(changes) > verifyMaxContentFiles {
		changes = changes[:verifyMaxContentFiles:verifyMaxContentFiles]
	}

	var beforePaths []string
	for _, c := range changes {
		if c.Status != verify.ChangeAdded {
			beforePaths = append(beforePaths, beforePathOf(c))
		}
	}
	// No commit to compare with (a repository with no commits, or no
	// repository): every before side stays unread.
	blobs, blobErr := acquiregit.BlobsAt(ctx, root, rev, beforePaths)

	for i := range changes {
		c := &changes[i]
		if c.Status != verify.ChangeDeleted {
			b, _, err := security.ReadFileContained(root, c.Path, security.WithMaxBytes(verifyMaxFileBytes))
			switch {
			case err == nil:
				c.After, c.AfterRead = b, true
			case errors.Is(err, fs.ErrNotExist) && explicit != nil:
				c.Status = verify.ChangeDeleted
			}
		}
		if c.Status == verify.ChangeAdded || blobErr != nil {
			continue
		}
		b, atBase := blobs[beforePathOf(*c)]
		switch {
		case atBase && len(b) <= verifyMaxFileBytes:
			c.Before, c.BeforeRead = b, true
		case !atBase && explicit != nil && c.Status == verify.ChangeModified:
			// Named by the caller and not at base: the change added it.
			c.Status = verify.ChangeAdded
		}
	}
	return changes, nil
}

func beforePathOf(c verify.FileChange) string {
	if c.OldPath != "" {
		return c.OldPath
	}
	return c.Path
}

// changeStatus maps one git status entry onto what happened to the file.
func changeStatus(e acquiregit.StatusEntry) verify.ChangeStatus {
	switch {
	case e.Untracked() || e.X == 'A' || e.Y == 'A':
		return verify.ChangeAdded
	case e.Deleted():
		return verify.ChangeDeleted
	case e.OrigPath != "":
		return verify.ChangeRenamed
	default:
		return verify.ChangeModified
	}
}

// changedPathsOf is the change set's paths, as the contract questions take it.
func changedPathsOf(changes []verify.FileChange) []string {
	out := make([]string, 0, len(changes))
	for _, c := range changes {
		out = append(out, c.Path)
	}
	return out
}

// ------------------------------------------------------------ source reader

// sourceReader reads one version of a file with the indexer's own parser and
// analyzers, so a definition, a table write or a configuration key here is
// what the index would record for the same bytes.
type sourceReader struct {
	parsers parse.Registry
}

func (r sourceReader) Read(ctx stdctx.Context, path string, src []byte) (verify.SourceFacts, error) {
	var facts verify.SourceFacts
	var symbols []model.Symbol
	var refs []parse.Reference
	if p := r.parsers.ForFile(path); p != nil && parse.ExtractsDefinitions(p.Language()) {
		res, err := p.Parse(ctx, path, src)
		if err != nil {
			return facts, err
		}
		// Only a clean parse is compared: a definition a partial parse missed
		// would read as removed.
		if res.Status == parse.StatusOK {
			facts.Parsed = true
			symbols, refs = res.Symbols, res.References
		}
	}

	lines := strings.Split(string(src), "\n")
	nameOf := make(map[string]string, len(symbols))
	for _, s := range symbols {
		fqn := s.FQN
		if fqn == "" {
			fqn = model.DefaultFQN(path, s.Name) // what analyze attributes against
		}
		nameOf[fqn] = s.Name
		start, end := s.Range.Start.Line, s.Range.End.Line
		d := verify.Definition{
			Name:        s.Name,
			Kind:        string(s.Kind),
			Line:        start,
			Params:      s.ParamCount,
			Declaration: dryrun.DeclarationSignature(lines, s.Range),
			Test:        capability.IsTestSymbol(string(s.Kind), s.Name, path),
		}
		if start >= 1 && end >= start && end <= len(lines) {
			d.Body = strings.Join(lines[start-1:end], "\n")
		}
		seen := map[string]bool{}
		for _, ref := range refs {
			if l := ref.Range.Start.Line; l >= start && l <= end && !seen[ref.Name] {
				seen[ref.Name] = true
				d.References = append(d.References, ref.Name)
			}
		}
		sort.Strings(d.References)
		facts.Definitions = append(facts.Definitions, d)
	}

	an := analyze.File(path, src, symbols)
	for _, a := range an.Accesses {
		if a.Mode != db.AccessWrite && a.Mode != db.AccessReadWrite {
			continue
		}
		facts.TableWrites = append(facts.TableWrites, verify.TableWrite{
			Table: a.Table, Symbol: nameOf[a.SrcSymbolFQN], Line: a.Line, Certain: a.Certain,
		})
	}
	for _, s := range an.Symbols {
		if s.Kind == model.KindConfiguration {
			facts.ConfigKeys = append(facts.ConfigKeys, verify.ConfigKey{Name: s.Name, Line: s.Range.Start.Line})
		}
	}
	for _, c := range an.ConfigReads {
		facts.ConfigKeys = append(facts.ConfigKeys, verify.ConfigKey{Name: c.Key, Line: c.Line})
	}
	return facts, nil
}

// -------------------------------------------------------------- index graph

// indexGraph answers callers and tests from the committed index.
type indexGraph struct {
	deps  capability.Deps
	graph *graph.Graph
	runID int64
	// found collects every test hit Tests returned, for the plan of what
	// to run that verify prints after its findings. Nil collects nothing.
	found *[]tests.TestHit
	// edges collects every call edge Callers relied on, for --evidence.
	// Nil collects nothing.
	edges *edgeRecorder
}

// edgeRecorder is what verify --evidence needs from the index questions:
// the call edges the caller question read at or above the floor, the walks
// the upstream question made (each a target and what it reached), and the
// floor itself.
type edgeRecorder struct {
	floor model.Confidence
	keys  []edgeKey
	walks []evidenceWalk
}

// definitions are the indexed definitions named name in path.
func (x indexGraph) definitions(ctx stdctx.Context, path, name string) (*capability.SymbolIndex, []capability.Symbol, error) {
	idx, err := x.deps.SymbolIndex(ctx, x.runID)
	if err != nil {
		return nil, nil, err
	}
	var out []capability.Symbol
	for _, s := range idx.ByName(name) {
		if s.FilePath == path {
			out = append(out, s)
		}
	}
	return idx, out, nil
}

func (x indexGraph) Callers(ctx stdctx.Context, path, name string, floor model.Confidence) (verify.CallerSet, error) {
	idx, defs, err := x.definitions(ctx, path, name)
	if err != nil || len(defs) == 0 {
		return verify.CallerSet{}, err
	}
	set := verify.CallerSet{Found: true}
	seen := map[string]bool{}
	if x.edges != nil {
		x.edges.floor = floor
	}
	for _, d := range defs {
		res, err := x.graph.NeighboursDetailed(ctx, d.ID, graph.Incoming, []model.EdgeKind{model.EdgeCalls}, model.ConfidenceLow)
		if err != nil {
			return verify.CallerSet{}, err
		}
		set.Truncated = set.Truncated || res.Truncated
		for _, n := range res.Neighbours {
			if !n.Confidence.AtLeast(floor) {
				set.BelowFloor++
				continue
			}
			caller, ok := idx.Lookup(n.SymbolID)
			if !ok {
				continue
			}
			line := n.Evidence.Range.Start.Line
			if x.edges != nil {
				x.edges.keys = append(x.edges.keys, edgeKey{
					src: n.SymbolID, dst: d.ID, kind: string(n.Kind), file: n.Evidence.FilePath, line: line,
				})
			}
			key := fmt.Sprintf("%s\x00%s\x00%d", caller.FilePath, caller.Name, line)
			if seen[key] {
				continue
			}
			seen[key] = true
			set.Callers = append(set.Callers, verify.Caller{
				Name: caller.Name, Path: caller.FilePath, Line: line, Confidence: n.Confidence,
			})
		}
	}
	sort.SliceStable(set.Callers, func(i, j int) bool {
		a, b := set.Callers[i], set.Callers[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Name < b.Name
	})
	return set, nil
}

func (x indexGraph) Tests(ctx stdctx.Context, path, name string) (verify.TestSet, error) {
	_, defs, err := x.definitions(ctx, path, name)
	if err != nil || len(defs) == 0 {
		return verify.TestSet{}, err
	}
	set := verify.TestSet{Found: true}
	for _, d := range defs {
		rep, err := tests.FindTestsForTarget(ctx, x.deps, x.runID, capability.Target{
			SymbolID: d.ID, Name: d.Name, FQN: d.FQN, Kind: d.Kind, FilePath: d.FilePath, Exported: d.Exported,
		}, tests.Options{})
		if err != nil {
			return verify.TestSet{}, err
		}
		if x.found != nil {
			*x.found = append(*x.found, rep.Tests...)
		}
		for _, t := range rep.Tests {
			set.Tests = append(set.Tests, verify.CoveringTest{
				Name: t.Name, Path: t.FilePath, Signal: string(t.Strongest), Confidence: t.Confidence,
			})
		}
	}
	return set, nil
}

func (x indexGraph) Upstream(ctx stdctx.Context, path, name string, floor model.Confidence) ([]string, error) {
	_, defs, err := x.definitions(ctx, path, name)
	if err != nil || len(defs) == 0 {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range defs {
		rep, err := impact.AnalyzeTarget(ctx, x.deps, x.runID, capability.Target{
			SymbolID: d.ID, Name: d.Name, FQN: d.FQN, Kind: d.Kind, FilePath: d.FilePath, Exported: d.Exported,
		}, impact.Options{MinConfidence: floor})
		if err != nil {
			return nil, err
		}
		if x.edges != nil {
			x.edges.floor = floor
			x.edges.walks = append(x.edges.walks, walkOf(d.ID, rep))
		}
		for _, group := range [][]impact.Impacted{rep.Direct, rep.Indirect} {
			for _, im := range group {
				if !seen[im.Name] {
					seen[im.Name] = true
					out = append(out, im.Name)
				}
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// ------------------------------------------------------------------ policy

// policySource evaluates the declared policy rules that read the index as it
// stands. Rules that compare two revisions, and the architecture rule that
// verify's own architecture question already answers, are left to
// `graphlume policy check` and named as not evaluated here.
type policySource struct {
	g *Global
	s *session
}

func (p policySource) Check(ctx stdctx.Context) (verify.PolicyReport, error) {
	cfg := p.g.Config()
	declared := cfg.Policy
	var out verify.PolicyReport
	for _, r := range []struct {
		name string
		set  bool
	}{
		{policy.RuleMaxBlastRadius, declared.MaxBlastRadius != nil},
		{policy.RuleNoNewCycles, declared.NoNewCycles != nil},
		{policy.RuleContracts, declared.Contracts != nil},
	} {
		if r.set {
			out.NotEvaluated = append(out.NotEvaluated, fmt.Sprintf(
				"Policy rule %s compares two revisions or an estate, so verify does not evaluate it; 'graphlume policy check --base <rev>' does.",
				r.name))
		}
	}
	sub := policy.Policy{ForbidEdge: declared.ForbidEdge, MaxOutDegree: declared.MaxOutDegree, Acyclic: declared.Acyclic}
	if len(sub.ForbidEdge) == 0 && sub.MaxOutDegree == nil && sub.Acyclic == nil {
		return out, nil
	}
	res, err := policycheck.Evaluate(ctx, policycheck.Env{
		Policy:     sub,
		Root:       cfg.RepoRoot,
		Reg:        p.s.reg,
		RunID:      p.s.runID,
		LocalIndex: p.g.DBPath(),
		Log:        p.g.Log(),
		Diff: func(stdctx.Context, model.Confidence) (impact.DiffReport, error) {
			return impact.DiffReport{}, errors.New("verify evaluates no rule that needs a revision range")
		},
		Arch: func(stdctx.Context) (architecture.Report, error) {
			return architecture.Report{}, architecture.ErrNoModel
		},
		Contracts: func(stdctx.Context, string) (*multirepo.ContractReport, error) {
			return nil, errors.New("verify evaluates no estate rule")
		},
	})
	if err != nil {
		return out, err
	}
	out.Evaluated = res.Evaluated
	out.NotEvaluated = append(out.NotEvaluated, res.Notes...)
	for _, v := range res.Violations {
		out.Violations = append(out.Violations, verify.PolicyViolation{
			RuleID: v.RuleID, Severity: string(v.Severity), Message: v.Message,
			Path: v.Path, Line: v.Line, Confidence: model.Confidence(v.Confidence),
		})
	}
	return out, nil
}
