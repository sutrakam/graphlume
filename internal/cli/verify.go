package cli

import (
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/arch"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/compile"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
	"github.com/satyendrakumarsingh/graphlume/internal/verify"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// newVerifyCmd checks a change against the code, the index and, when one is
// given, the contract it was compiled from.
//
// This is the half of the loop that did not exist. `graphlume compile` states
// what a task is; nothing then asked whether the change that followed honoured
// it. `doctor --verify-index` checks that the graph is internally consistent,
// which is a different question entirely.
func newVerifyCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Check a change against the code, the index and, optionally, its task contract",
		Long: `Reads what changed (by default the working tree against HEAD, from git status
-z with renames; --base <rev> measures from another revision; --changed names
the files instead) and, optionally, a contract produced by
'graphlume compile --json' or by the prompt tool, and answers:

  A. Did a signature change or removal leave a caller in an untouched file?
     A caller a compiler proved (exact) is a fact; high and below are leads.
  B. Does a test reach each changed definition, and each edited test reach one?
  C. Does the change newly write a table, or use a new configuration key name?
     Key names only: a value is never read.
  D. Does it break a declared policy rule, or touch a credential file?
  E. With a contract: did the change stay inside its declared scope, and do
     the contract's blast radius, tests and architecture rules still hold?

Every finding carries its evidence and says whether it is a FACT or a LEAD. A
violation on a compiler-proven edge is a fact; one on a heuristic edge is a
lead, because the edge itself may be wrong. Presenting the two identically makes
the report either alarmist or ignorable, and both end with it switched off.

  graphlume verify
  graphlume compile "Add idempotency to payment callbacks" --json > contract.json
  graphlume verify --contract contract.json
  graphlume verify --base origin/main

Exit codes are the point of the command:

  0  pass       every question asked, nothing found
  0  advisory   findings exist, all of them leads
  1  fail       at least one fact
  3  unverified there was nothing to check against

'unverified' is deliberately not 'pass'. "We looked and found nothing" and
"there was nothing to look at" must not render the same, or the gate stops
gating on the day contract generation breaks and nobody notices.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runVerify(cmd, g)
		},
	}

	cmd.Flags().String("contract", "", "path to a contract from 'graphlume compile --json' or the prompt tool; without one, scope drift is not checked")
	cmd.Flags().String("base", "", "revision the change is measured from (default HEAD: the uncommitted working tree)")
	cmd.Flags().String("changed", "", "comma-separated changed file paths (default: read from git)")
	cmd.Flags().String("changed-from", "", "file holding one changed path per line ('-' for stdin)")
	cmd.Flags().String("min-confidence", "", "raise the confidence floor findings rest on (exact|high|medium|low)")
	cmd.Flags().Bool("local-proof-only", false, "refuse to verify against compiler proof pulled from CI or a snapshot; exact must mean proved on this machine")
	cmd.Flags().String("evidence", "", "also write the edges the answer relied on, with tiers, both ends as file:line, the index commit and proof provenance, to this JSON file (schema graphlume.evidence/v1)")
	cmd.Flags().Bool("fail-on-leads", false, "exit non-zero when only leads were found")
	addFailOnGate(cmd, "fail-on-leads", "leads")
	return cmd
}

func runVerify(cmd *cobra.Command, g *Global) error {
	ctx := cmd.Context()

	// No contract is a contract with no scope: the contract questions say
	// they could not be asked, and the diff checks run on their own.
	var contract compile.Contract
	if contractPath, _ := cmd.Flags().GetString("contract"); contractPath != "" {
		raw, err := os.ReadFile(contractPath) //nolint:gosec // operator-supplied path
		if err != nil {
			return fmt.Errorf("verify: read contract %s: %w", contractPath, err)
		}
		if err := json.Unmarshal(raw, &contract); err != nil {
			return fmt.Errorf("verify: parse contract %s (expected the output of 'graphlume compile --json'): %w",
				contractPath, err)
		}
	}
	if localOnly, _ := cmd.Flags().GetBool("local-proof-only"); localOnly {
		dir := filepath.Dir(g.DBPath())
		if rec, ok := proofsource.Load(dir); ok {
			return fmt.Errorf("%w: --local-proof-only: this index's compiler proof was %s; rebuild it here "+
				"('graphlume index --full' then 'graphlume resolve') and remove %s",
				errInvalidArgument, rec.Label(), proofsource.Path(dir))
		}
	}
	explicit, err := explicitChanged(cmd)
	if err != nil {
		return err
	}
	base, _ := cmd.Flags().GetString("base")
	base = strings.TrimSpace(base)
	if strings.HasPrefix(base, "-") {
		return fmt.Errorf("--base %q is a revision, not an option", base)
	}

	s, err := openQuery(ctx, g)
	if err != nil {
		return err
	}
	defer s.close()

	changes, err := readChangeSet(ctx, g.Config().RepoRoot, base, explicit)
	if err != nil {
		return err
	}

	evidencePath, _ := cmd.Flags().GetString("evidence")
	var edges *edgeRecorder
	if evidencePath != "" {
		edges = &edgeRecorder{}
	}

	var found []tests.TestHit
	opts := []verify.Option{
		verify.WithArchitecture(archSource{reg: s.reg, model: g.Config().Architecture}, s.runID),
		verify.WithChanges(changes, sourceReader{parsers: parse.NewRegistry()}),
		verify.WithIndexGraph(indexGraph{
			deps:  capability.NewDeps(s.reg, graph.NewForRun(s.db, s.runID)),
			graph: graph.NewForRun(s.db, s.runID),
			runID: s.runID,
			found: &found,
			edges: edges,
		}),
		verify.WithPolicy(policySource{g: g, s: s}),
	}
	if raw, _ := cmd.Flags().GetString("min-confidence"); raw != "" {
		c := model.Confidence(raw)
		if !c.Valid() {
			return fmt.Errorf("--min-confidence %q is not one of exact, high, medium, low", raw)
		}
		opts = append(opts, verify.WithMinConfidence(c))
	}

	changed := changedPathsOf(changes)
	rep, err := verify.New(opts...).Verify(ctx, contract, changed)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	if edges != nil {
		floor := edges.floor
		if floor == "" {
			// Neither index question was asked; the floor is the one they
			// would have used.
			floor = model.ConfidenceMedium
			if raw, _ := cmd.Flags().GetString("min-confidence"); model.Confidence(raw).Rank() > floor.Rank() {
				floor = model.Confidence(raw)
			}
		}
		doc, err := verifyEvidence(ctx, g, s, base, floor, edges)
		if err != nil {
			return fmt.Errorf("verify: %w", err)
		}
		if err := writeEvidenceFile(evidencePath, doc); err != nil {
			return fmt.Errorf("verify: %w", err)
		}
	}
	// What to run: the tests the index found reaching the changed
	// definitions, each once, in the fewest runner commands.
	plan := tests.MinimalCommands(tests.StrongestPerTest(found), tests.RootWorkspace(g.Config().RepoRoot))

	if jsonOut, _ := cmd.Flags().GetBool("json"); jsonOut {
		if err := emitJSON(cmd.OutOrStdout(), verifyOutput{Report: rep, ChangedFiles: changed, TestPlan: plan}); err != nil {
			return err
		}
	} else {
		renderVerify(cmd, rep)
		writeTestPlan(cmd.OutOrStdout(), plan)
	}

	code := rep.Disposition.ExitCode()
	if failLeads, _ := cmd.Flags().GetBool("fail-on-leads"); failLeads && rep.Disposition == verify.DispositionAdvisory {
		code = 1
	}
	if code != 0 {
		// Returned, not os.Exit'd, so the codes are testable — see ExitCodeError.
		// Silent because the report is already on stdout: the code is the verdict,
		// and an "error:" line under it would read as a malfunction instead.
		legacy := code
		if code == 2 {
			// Unverified is "could not check", an operational answer.
			code = exitCodeOperational
		}
		return &ExitCodeError{Code: code, Legacy: legacy, Silent: true,
			Err: fmt.Errorf("verify: %s", rep.Disposition)}
	}
	return nil
}

// verifyOutput is verify --json: the report, the change set it was asked
// about, and the commands that run the tests found reaching that change.
// `graphlume report pr --verify` reads it back.
type verifyOutput struct {
	verify.Report
	ChangedFiles []string       `json:"changed_files"`
	TestPlan     tests.TestPlan `json:"test_plan"`
}

// explicitChanged reads the change set from whichever flag supplied it, or
// returns nil when neither did and the change set is to be read from git.
//
// git status --porcelain -z covers staged, unstaged and untracked files in
// one read, so the default and a caller's own list cannot disagree about
// which of those count; a caller who wants a different set names it.
func explicitChanged(cmd *cobra.Command) ([]string, error) {
	inline, _ := cmd.Flags().GetString("changed")
	from, _ := cmd.Flags().GetString("changed-from")

	switch {
	case inline != "" && from != "":
		return nil, errors.New("pass --changed or --changed-from, not both")
	case inline != "":
		return nonNil(splitNonEmpty(inline, ",")), nil
	case from == "":
		return nil, nil
	}

	var raw []byte
	var err error
	if from == "-" {
		raw, err = io.ReadAll(cmd.InOrStdin())
	} else {
		raw, err = os.ReadFile(from) //nolint:gosec // operator-supplied path
	}
	if err != nil {
		return nil, fmt.Errorf("verify: read changed paths: %w", err)
	}
	return nonNil(splitNonEmpty(string(raw), "\n")), nil
}

// nonNil keeps an empty named change set distinct from "read it from git".
func nonNil(paths []string) []string {
	if paths == nil {
		return []string{}
	}
	return paths
}

func splitNonEmpty(s, sep string) []string {
	var out []string
	for _, p := range strings.Split(s, sep) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func renderVerify(cmd *cobra.Command, rep verify.Report) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "VERIFY: %s\n\n", strings.ToUpper(string(rep.Disposition)))

	if len(rep.Findings) == 0 {
		fmt.Fprintf(out, "No findings.\n")
	}
	for _, f := range rep.Findings {
		fmt.Fprintf(out, "[%s] %s\n", strings.ToUpper(string(f.Standing)), f.Summary)
		if f.Evidence != "" {
			fmt.Fprintf(out, "  evidence: %s\n", f.Evidence)
		}
		if f.Detail != "" {
			fmt.Fprintf(out, "  %s\n", f.Detail)
		}
	}

	// Exclusions and unknowns are printed, always. A gate that silently filters
	// is the failure mode both compile and verify are built to avoid.
	if len(rep.Excluded) > 0 {
		fmt.Fprintf(out, "\nNOT CHECKED\n")
		for _, e := range rep.Excluded {
			fmt.Fprintf(out, "  %s\n", e.Reason)
		}
	}
	if len(rep.Unknowns) > 0 {
		fmt.Fprintf(out, "\nUNKNOWN\n")
		for _, u := range rep.Unknowns {
			fmt.Fprintf(out, "  %s\n", u)
		}
	}
}

// archSource adapts capability/architecture to verify's port.
type archSource struct {
	reg   architecture.Registry
	model arch.Model
}

func (a archSource) Check(ctx stdctx.Context, runID int64, min model.Confidence) (architecture.Report, error) {
	return architecture.Check(ctx, a.reg, runID, a.model, min)
}

// archView and impactView adapt the same capabilities to compile's ports, so a
// contract is compiled knowing the declared rules and the blast radius rather
// than only the context pack.
type archView struct {
	resolver *arch.Resolver
	model    arch.Model
}

func (v archView) ComponentOf(path string) string { return v.resolver.ComponentOf(path) }
func (v archView) Rules() []arch.Rule             { return v.model.Rules }

type impactView struct {
	deps  capability.Deps
	runID int64
}

// Reach maps a capability report into the terms a contract can state.
//
// A target the index does not hold is NOT an error: it is an unresolved Reach,
// which the contract reports as a named gap. Treating it as a failure would make
// one unindexed symbol prevent the whole contract from compiling.
func (v impactView) Reach(ctx stdctx.Context, target string) (compile.Reach, error) {
	rep, err := impact.Analyze(ctx, v.deps, v.runID, target)
	if err != nil {
		var amb *capability.AmbiguousTargetError
		if errors.Is(err, capability.ErrTargetNotFound) || errors.As(err, &amb) {
			return compile.Reach{Resolved: false}, nil
		}
		return compile.Reach{}, err
	}

	r := compile.Reach{
		Resolved:  true,
		Target:    rep.Target.Name,
		Floor:     string(rep.ConfidenceFloor),
		Hidden:    rep.LowConfidenceHidden,
		Truncated: rep.Truncated,
	}
	// Dispatch is included, and its omission was a real gap: a symbol reached
	// through interface or virtual dispatch is not called by name anywhere, so it
	// is exactly the caller a human reviewer misses — which is the case a blast
	// radius exists to catch. Leaving it out made the contract quietly narrower
	// than the analysis that produced it.
	//
	// Ordered strongest claim first so the dedup below keeps the stronger one:
	// a symbol proven to call the target directly should not be described as
	// merely reachable through dispatch.
	seen := make(map[string]struct{})
	add := func(im impact.Impacted, evidence string) {
		key := im.FilePath + "#" + im.Name
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		r.Callers = append(r.Callers, compile.Reached{
			Symbol:     im.Name,
			Path:       im.FilePath,
			Kind:       im.Kind,
			Depth:      im.Depth,
			Confidence: string(im.Confidence),
			// Marked, not dropped. A test that calls the target is reached the
			// same way a caller is, but it means the opposite thing: leaving it
			// unmarked makes `verify` report every covering test as a caller the
			// change forgot to update, which is noise on exactly the changes that
			// were best covered.
			IsTest:   capability.IsTestSymbol(im.Kind, im.Name, im.FilePath),
			Evidence: evidence,
		})
	}

	for _, group := range [][]impact.Impacted{rep.Direct, rep.Indirect} {
		for _, im := range group {
			add(im, firstEvidence(im))
		}
	}
	for _, d := range rep.Dispatch {
		// Its own sentence, not a file:line, because a dispatch reach HAS no call
		// site — that is the whole claim. Handing back an empty evidence string
		// would make it read as an ordinary caller the analysis merely failed to
		// locate, when in fact no call names it and that is precisely why a human
		// reviewer misses it.
		add(d.Impacted, d.Detail)
	}

	tr, err := tests.FindTests(ctx, v.deps, v.runID, target)
	if err != nil {
		var amb *capability.AmbiguousTargetError
		if errors.Is(err, capability.ErrTargetNotFound) || errors.As(err, &amb) {
			return r, nil
		}
		return compile.Reach{}, err
	}
	for _, t := range tr.Tests {
		r.Tests = append(r.Tests, compile.TestRef{
			Name:       t.Name,
			Path:       t.FilePath,
			Signal:     string(t.Strongest),
			Confidence: string(t.Confidence),
		})
	}
	return r, nil
}

func firstEvidence(im impact.Impacted) string {
	if len(im.Evidence) == 0 {
		return ""
	}
	e := im.Evidence[0]
	return fmt.Sprintf("%s:%d", e.FilePath, e.Range.Start.Line)
}

// compilePorts builds the ports for a contract compiled against this index.
func compilePorts(s *session, g *Global) compile.Ports {
	m := g.Config().Architecture
	return compile.Ports{
		Architecture: archView{resolver: arch.NewResolver(m), model: m},
		Impact: impactView{
			// Cached: a contract asks for the reach of up to three targets,
			// and each one would load the run's whole symbol table again.
			deps:  capability.NewDeps(s.reg, graph.NewForRun(s.db, s.runID)),
			runID: s.runID,
		},
	}
}
