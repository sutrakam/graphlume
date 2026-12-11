package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/reviewbrief"
)

// The review_brief prompt: the changed symbols of a commit range, ordered by
// raw factors (internal/capability/reviewbrief says which and why there is
// no score), followed by the review a user would ask for, in that order.
//
// The factors are measured by what already measures them, so the prompt and
// the tools cannot disagree: the diff is the changes tool's analysis (and
// shares its cache), churn is counted the way hotspots counts it, and
// violations are `graphlume policy check` run through the report runner,
// exactly as the policy tool runs it.

// reviewBriefLimit bounds the entries the prompt lists. The rest are paged
// through the changes tool, which the message names.
const reviewBriefLimit = 50

func (s *Server) reviewBrief(ctx context.Context, base, head string) (string, error) {
	if head == "" {
		head = "HEAD"
	}
	runID, _, err := s.currentRun(ctx)
	if err != nil {
		return "", fmt.Errorf("no index is open (%w); run graphlume index, then ask again", err)
	}
	if s.deps.Graph == nil {
		return "", errors.New("this server has no graph, so the change cannot be followed to its callers")
	}
	if s.headRepo == nil || !s.headRepo.IsRepo() {
		return "", errors.New("this project is not a git repository, so there is no commit range to brief; ask callers about one symbol instead")
	}

	rep, err := s.diffs.analyze(ctx, s.headRepo, fmt.Sprintf("%d|", runID), base, head, func(ctx context.Context) (impact.DiffReport, error) {
		return impact.AnalyzeDiff(ctx, s.capDeps, runID, impact.DiffRequest{
			Changes:   s.headRepo,
			BaseRev:   base,
			HeadRev:   head,
			Runs:      s.deps.Registry,
			Revisions: s.headRepo,
			IndexRoot: resolvedRoot(s.deps.Config.RepoRoot),
		})
	})
	if err != nil {
		return "", fmt.Errorf("the range %s..%s could not be read: %w", base, head, err)
	}

	in := reviewbrief.Input{Diff: rep}
	var notes []string
	if s.deps.History != nil {
		paths := make([]string, 0, len(rep.Seeds))
		for _, sd := range rep.Seeds {
			paths = append(paths, sd.FilePath)
		}
		ch, err := hotspots.Churn(ctx, s.deps.History, paths, 0)
		if err != nil {
			notes = append(notes, fmt.Sprintf("Churn is unknown: %v.", err))
		} else {
			in.Churn, in.ChurnKnown, in.ChurnCommits = ch.Commits, true, ch.CommitsRead
			notes = append(notes, ch.Notes...)
		}
	}
	if s.deps.Reports != nil {
		vs, evaluated, note := s.briefPolicy(ctx, base, head)
		in.Violations, in.PolicyEvaluated = vs, evaluated
		if note != "" {
			notes = append(notes, note)
		}
	}
	// The diff's own unknowns include an index built at another revision
	// than the range, which makes every factor describe other code.
	for _, u := range rep.Unknown {
		notes = append(notes, "Unknown: "+u.Detail)
	}

	var b strings.Builder
	b.WriteString(reviewbrief.Render(reviewbrief.Build(in), reviewBriefLimit))
	for _, n := range notes {
		b.WriteString(n)
		b.WriteByte('\n')
	}
	steps := []string{
		"Work down the brief in its order. For each entry, call callers and check every caller against the new behaviour; " +
			"a proven (exact) caller is a fact, a high, medium or low one a lead to verify.",
	}
	if s.hasTool("impact") {
		steps = append(steps, "For each entry with callers, call impact and read what it could not see.")
	}
	steps = append(steps,
		"For each entry marked untested, name the test that should cover it, or say none can.",
		"For each policy violation, quote the rule and its evidence.",
		"Report, most serious first: callers the change breaks, behaviour callers rely on, missing tests, policy "+
			"violations. Give the file and line for each, and say what the index could not see.")
	return workflow(b.String(), steps), nil
}

// briefPolicy runs `graphlume policy check` for the range and returns its
// violations, whether any rule was evaluated, and a note when it could not
// run. A policy that evaluates nothing is not a pass, and is said so.
func (s *Server) briefPolicy(ctx context.Context, base, head string) ([]reviewbrief.Violation, bool, string) {
	out, err := s.deps.Reports.Run(ctx, "policy", "check", flag("base", base), flag("head", head), "--format=json")
	if err != nil {
		return nil, false, fmt.Sprintf("Policy violations are unknown: the policy check could not run (%v).", err)
	}
	// Exit 1 is the check's verdict: a violation was found, the report is printed.
	if out.ExitCode != 0 && out.ExitCode != 1 {
		return nil, false, fmt.Sprintf("Policy violations are unknown: the policy check exited %d.", out.ExitCode)
	}
	var res struct {
		Evaluated  []string                `json:"evaluated"`
		Violations []reviewbrief.Violation `json:"violations"`
	}
	if err := json.Unmarshal(out.Stdout, &res); err != nil {
		return nil, false, fmt.Sprintf("Policy violations are unknown: the policy check's output could not be read (%v).", err)
	}
	return res.Violations, len(res.Evaluated) > 0, ""
}
