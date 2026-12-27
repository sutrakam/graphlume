package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/diffguard"
	"github.com/sutrakam/graphlume/internal/estate"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/langdetect"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/report"
	"github.com/sutrakam/graphlume/internal/security"
)

func newPRImpactCmd(g *Global) *cobra.Command {
	var base string
	var head string
	var outPath string
	var verifyPath string
	var membersPath string
	var asMember string
	var evidencePath string

	cmd := &cobra.Command{
		Use:   "pr-impact",
		Short: "Direct PR & commit diff impact analysis and review dashboard",
		Long: `Inspects a git range (such as a pull request branch) against a base branch,
maps modified line spans to indexed symbols, and renders an immediate PR impact
dashboard in GitHub-ready Markdown or JSON, with an overall verdict
(BLOCK, REVIEW or APPROVE) from policy, guard and verify. BLOCK exits 1.

  graphlume pr-impact
  graphlume pr-impact --base main
  graphlume pr-impact --base origin/main --head feature-branch --out comment.md
  graphlume pr-impact --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			root := g.Config().RepoRoot

			repo, err := acquiregit.Open(root)
			if err != nil {
				return fmt.Errorf("pr-impact: open repository at %s: %w", root, err)
			}
			if !repo.IsRepo() {
				return fmt.Errorf("pr-impact: %s is not a git repository", root)
			}

			// Resolve default base branch if not explicitly provided
			if base == "" {
				base = resolveDefaultBase(ctx, repo)
			}
			if head == "" {
				head = "HEAD"
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			opts := impact.Options{
				MinConfidence: impact.DefaultMinConfidence,
			}

			deps := capability.NewDeps(s.reg, graph.NewForRun(s.db, s.runID))
			rep, err := impact.AnalyzeDiff(ctx, deps, s.runID, impact.DiffRequest{
				Changes:   repo,
				BaseRev:   base,
				HeadRev:   head,
				Runs:      s.reg,
				Revisions: repo,
				IndexRoot: canonicalRoot(root),
				Options:   opts,
			})
			if err != nil {
				return fmt.Errorf("pr-impact: analyze diff between %s and %s: %w", base, head, err)
			}

			var down []estate.DownstreamRepo
			if membersPath != "" {
				down, err = prDownstream(cmd, root, asMember, rep.ChangedFiles)
				if err != nil {
					return err
				}
			}

			verdict, pol, _, err := prVerdict(ctx, g, s, repo, base, head, verifyPath, rep, len(down))
			if err != nil {
				return err
			}

			if evidencePath != "" {
				doc, err := prImpactEvidence(ctx, g, s, rep)
				if err != nil {
					return fmt.Errorf("pr-impact: %w", err)
				}
				if err := writeEvidenceFile(evidencePath, doc); err != nil {
					return fmt.Errorf("pr-impact: %w", err)
				}
			}

			if g.JSON {
				if err := emitJSON(cmd.OutOrStdout(), struct {
					impact.DiffReport
					Verdict    report.Verdict          `json:"verdict"`
					Downstream []estate.DownstreamRepo `json:"downstream_repos,omitempty"`
				}{rep, verdict, down}); err != nil {
					return err
				}
				return verdictExit(verdict)
			}

			md := report.RenderPR(report.PRInput{
				Impact:  &rep,
				Policy:  pol,
				Verdict: &verdict,
			})

			if membersPath != "" {
				md += renderDownstream(down)
			}

			if outPath != "" {
				if err := os.WriteFile(outPath, []byte(md), 0o600); err != nil {
					return fmt.Errorf("pr-impact: write %s: %w", outPath, err)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "PR impact report written to %s\nVerdict: %s\n", outPath, verdict.Verdict)
				return verdictExit(verdict)
			}

			fmt.Fprint(cmd.OutOrStdout(), md)
			return verdictExit(verdict)
		},
	}

	cmd.Flags().StringVar(&base, "base", "", "the base revision to compare against (default: origin/main, main, or master)")
	cmd.Flags().StringVar(&head, "head", "HEAD", "the head revision of the pull request")
	cmd.Flags().StringVar(&verifyPath, "verify", "", "output of 'graphlume --json verify', read by the verdict (thresholds in .graphlume/review.yml)")
	cmd.Flags().StringVar(&membersPath, "members", "", "estate file; lists the repositories whose contracts (routes, shared tables) this change touches, with owners from their CODEOWNERS")
	cmd.Flags().StringVar(&asMember, "as", "", "the name of this repository in the estate file (default: the root directory's name)")
	cmd.Flags().StringVarP(&outPath, "out", "o", "", "write Markdown report to file instead of stdout")
	cmd.Flags().StringVar(&evidencePath, "evidence", "", "also write the edges the blast radius relied on, with tiers, both ends as file:line, the index commit and proof provenance, to this JSON file (schema graphlume.evidence/v1)")

	return cmd
}

func resolveDefaultBase(ctx context.Context, repo *acquiregit.Repo) string {
	candidates := []string{"origin/main", "main", "origin/master", "master", "HEAD~1"}
	for _, c := range candidates {
		if _, err := repo.ResolveRevision(ctx, c); err == nil {
			return c
		}
	}
	return "main"
}

// reviewConfigPath is where a repository tunes the verdict's thresholds.
const reviewConfigPath = ".graphlume/review.yml"

// maxReviewConfigBytes bounds review.yml; a larger file is refused, not read.
const maxReviewConfigBytes = 64 << 10

// loadReviewConfig reads .graphlume/review.yml under root over the defaults.
// A missing file is the defaults; an unreadable or malformed one is an error,
// so a verdict is never computed from thresholds the owner did not write.
func loadReviewConfig(root string) (report.ReviewConfig, error) {
	data, err := security.ReadRegularFile(filepath.Join(root, filepath.FromSlash(reviewConfigPath)), maxReviewConfigBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return report.DefaultReviewConfig(), nil
	}
	if err != nil {
		return report.DefaultReviewConfig(), fmt.Errorf("read %s: %w", reviewConfigPath, err)
	}
	return report.ParseReviewConfig(data)
}

// verdictExit is the exit code of a verdict: BLOCK is 1, anything else 0. The
// report is already printed, so the error is silent.
func verdictExit(v report.Verdict) error {
	if v.Verdict != report.VerdictBlock {
		return nil
	}
	return &ExitCodeError{
		Code: exitCodeVerdict, Legacy: 2, Silent: true,
		Err: fmt.Errorf("verdict BLOCK: %s", strings.Join(v.Reasons, "; ")),
	}
}

// guardHead is the head revision guard reads: "" (the working tree) for the
// default HEAD, so uncommitted edits are checked as before, and the named
// revision otherwise, read from git rather than from the checkout.
func guardHead(head string) string {
	if head == "" || head == "HEAD" {
		return ""
	}
	return head
}

// approximateImpact says why an impact report is approximate, or "" when the
// index was built at one end of the analysed range.
func approximateImpact(rep impact.DiffReport) string {
	if rep.RevisionMatchesRange {
		return ""
	}
	if rep.IndexedRevision == "" {
		return "the index's build revision is unknown"
	}
	return "the index was built at " + rep.IndexedRevision + ", not at this change's base or head"
}

// untracedImpact says what of a change the impact report could not trace, or
// "" when it traced all of it. Three cases:
//
//   - the report's level is unknown: the callers could not be determined, or
//     no changed file defines a symbol the index holds.
//   - a SQL file changed. A migration's DROP or ALTER lies in no definition,
//     even beside a CREATE that is one, and what it breaks is the code that
//     uses the table. Only a testdata file is not taken for a migration: a
//     test's file name is the author's to choose.
//   - a changed source file is not in the index, which at the change's head
//     is a deleted one, or was renamed: what still uses it by its old place
//     was not looked up. Go code in one package does not name its files.
func untracedImpact(rep impact.DiffReport) string {
	if rep.Risk.Level == impact.LevelUnknown {
		if rep.Risk.Undetermined != "" {
			return rep.Risk.Undetermined
		}
		return "the callers of a changed symbol could not be determined"
	}
	isSQL := func(p string) bool {
		return strings.EqualFold(path.Ext(p), ".sql") && !slices.Contains(strings.Split(p, "/"), "testdata")
	}
	var sqlFiles, source []string
	for _, p := range rep.ChangedFiles {
		old := rep.RenamedFrom[p]
		switch {
		case isSQL(p):
			sqlFiles = append(sqlFiles, p)
		case isSQL(old):
			sqlFiles = append(sqlFiles, old)
		case old != "" && holdsSource(old) && !sameGoPackage(old, p):
			source = append(source, old)
		}
	}
	for _, p := range rep.UnindexedFiles {
		if !strings.EqualFold(path.Ext(p), ".sql") && holdsSource(p) {
			source = append(source, p)
		}
	}
	var out []string
	if n := len(sqlFiles); n > 0 {
		out = append(out, fmt.Sprintf("%d changed SQL %s (%s): the code that uses its tables was not looked up", n, plural(n, "file", "files"), sqlFiles[0]))
	}
	if n := len(source); n > 0 {
		out = append(out, fmt.Sprintf("%d deleted, renamed or unindexed source %s (%s): what still uses it was not looked up", n, plural(n, "file", "files"), source[0]))
	}
	return strings.Join(out, "; ")
}

// sameGoPackage reports whether a rename left a Go file in its package.
func sameGoPackage(from, to string) bool {
	return path.Ext(from) == ".go" && path.Ext(to) == ".go" && path.Dir(from) == path.Dir(to) &&
		strings.HasSuffix(from, "_test.go") == strings.HasSuffix(to, "_test.go")
}

// holdsSource reports whether a path is named as program source, as opposed
// to data, markup or a format with no grammar.
func holdsSource(p string) bool {
	d, err := langdetect.New(nil)
	if err != nil {
		return true // cannot tell: say it was not traced
	}
	switch lang := d.Detect(p, nil, nil).Language; lang {
	case "", "markdown", "json", "json5", "yaml", "toml", "xml", "ini", "properties", "html", "css", "scss", "csv",
		"gitignore", "gitattributes", "diff", "rst", "asciidoc", "latex", "dotenv":
		return false
	default:
		return lang != langdetect.PlainText
	}
}

// prVerdict gathers policy, guard and verify and computes the verdict. Guard
// reads head from git unless it is HEAD (see guardHead); downstream counts
// the estate members a touched contract reaches. The guard findings are
// returned so a caller that annotates them does not run guard again.
func prVerdict(ctx context.Context, g *Global, s *session, repo *acquiregit.Repo, base, head, verifyPath string, rep impact.DiffReport, downstream int) (report.Verdict, *report.PolicyResult, []diffguard.Finding, error) {
	root := g.Config().RepoRoot
	cfg, err := loadReviewConfig(root)
	if err != nil {
		return report.Verdict{}, nil, nil, err
	}
	in := report.VerdictInput{
		Config: cfg, ChangedFiles: append(slices.Clone(rep.ChangedFiles), slices.Collect(maps.Values(rep.RenamedFrom))...),
		ApproximateImpact: approximateImpact(rep), DownstreamRepos: downstream,
		UntracedImpact: untracedImpact(rep),
	}
	if in.ApproximateImpact == "" {
		// An index at the base is a sound start for the blast radius, but the
		// policy and architecture rules below read the index's graph, which
		// holds none of the change's own edges: no APPROVE on that.
		why, err := indexBehindHead(ctx, s, repo.ResolveRevision, head)
		if err != nil {
			return report.Verdict{}, nil, nil, err
		}
		if why != "" {
			in.ApproximateImpact = why + ", so the rules were judged on the code before this change"
		}
	}

	var pol *report.PolicyResult
	if !g.Config().Policy.Empty() {
		res, err := evaluatePolicy(ctx, g, s, repo, base, head, &precomputed{diff: &rep, diffFloor: impact.DefaultMinConfidence})
		if err != nil {
			return report.Verdict{}, nil, nil, fmt.Errorf("pr-impact: policy: %w", err)
		}
		pol = policyForPR(&res)
		in.Policy = pol
	}

	gf, _, _, err := collectGuardFindings(ctx, g, base, guardHead(head), 5)
	if err != nil {
		return report.Verdict{}, nil, nil, fmt.Errorf("pr-impact: %w", err)
	}
	for _, f := range gf {
		in.Guard = append(in.Guard, report.GuardFinding{RuleID: f.RuleID, Severity: f.Severity, Message: f.Message, Path: f.FilePath, Line: f.Line})
	}

	if verifyPath != "" {
		in.Verify = &report.VerifyInput{}
		if err := readJSONFile(verifyPath, "disposition", in.Verify); err != nil {
			return report.Verdict{}, nil, nil, err
		}
	}
	return report.ComputeVerdict(in), pol, gf, nil
}

// prDownstream reads the estate named by --members and lists the member
// repositories that depend on a contract this change touches.
func prDownstream(cmd *cobra.Command, root, as string, changed []string) ([]estate.DownstreamRepo, error) {
	members, closeAll, err := openSystemMembers(cmd)
	if err != nil {
		return nil, fmt.Errorf("pr-impact: %w", err)
	}
	defer closeAll()
	if as == "" {
		as = filepath.Base(canonicalRoot(root))
	}
	fed, err := multirepo.New(multirepo.WithRunningVersion(Version))
	if err != nil {
		return nil, fmt.Errorf("pr-impact: %w", err)
	}
	rep, err := fed.Build(cmd.Context(), members)
	if err != nil {
		return nil, fmt.Errorf("pr-impact: estate: %w", err)
	}
	entries, err := systemMembers(cmd)
	if err != nil {
		return nil, err
	}
	roots := map[string]string{}
	for _, e := range entries {
		if dir := filepath.Dir(e.Index); filepath.Base(dir) == multirepo.GlobalRegistryDir {
			roots[e.Name] = filepath.Dir(dir)
		}
	}
	return estate.DownstreamRepos(rep, as, changed, roots), nil
}

// renderDownstream is the PR comment section for the repositories a change
// puts at risk.
func renderDownstream(down []estate.DownstreamRepo) string {
	var b strings.Builder
	b.WriteString("\n### Downstream repositories\n\n")
	if len(down) == 0 {
		b.WriteString("No repository in the estate depends on a route or shared table this change touches. This is a floor: protobuf contracts and repositories outside the estate are not read.\n")
		return b.String()
	}
	b.WriteString("| Repository | Contract | Owners |\n|---|---|---|\n")
	for _, d := range down {
		var cs []string
		for _, c := range d.Contracts {
			cs = append(cs, c.Kind+" "+c.Name)
		}
		owners := strings.Join(d.Owners, ", ")
		if owners == "" {
			owners = "none found"
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", d.Repo, strings.Join(cs, "; "), owners)
	}
	return b.String()
}
