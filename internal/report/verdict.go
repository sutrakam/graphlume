package report

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sutrakam/graphlume/internal/compat"
)

// Verdict values: the one-word answer a pull request gets.
const (
	VerdictBlock   = "BLOCK"
	VerdictReview  = "REVIEW"
	VerdictApprove = "APPROVE"
)

// Verdict is the overall answer for a change and the reasons for it. Reasons
// always has at least one entry, so an APPROVE says what it rests on.
type Verdict struct {
	Verdict string   `json:"verdict"`
	Reasons []string `json:"reasons"`
}

// ReviewConfig is .graphlume/review.yml: where the verdict's thresholds sit.
// A zero count disables that threshold.
type ReviewConfig struct {
	// BlockOnPolicyErrors makes a policy violation of severity error a BLOCK.
	BlockOnPolicyErrors bool `yaml:"block_on_policy_errors"`
	// BlockOnGuard makes a blocking guard finding a BLOCK.
	BlockOnGuard bool `yaml:"block_on_guard"`
	// BlockVerifyFacts is the number of verify facts at which the change is
	// blocked.
	BlockVerifyFacts int `yaml:"block_verify_facts"`
	// ReviewVerifyLeads is the number of verify leads at which a person
	// should look.
	ReviewVerifyLeads int `yaml:"review_verify_leads"`
	// ReviewOnWarnings sends policy warnings and guard warnings to REVIEW.
	ReviewOnWarnings bool `yaml:"review_on_warnings"`
}

// DefaultReviewConfig is what a repository without a review.yml gets.
func DefaultReviewConfig() ReviewConfig {
	return ReviewConfig{
		BlockOnPolicyErrors: true,
		BlockOnGuard:        true,
		BlockVerifyFacts:    1,
		ReviewVerifyLeads:   1,
		ReviewOnWarnings:    true,
	}
}

// ParseReviewConfig reads review.yml over the defaults; a key it does not
// know is an error, so a misspelt threshold is not silently the default.
func ParseReviewConfig(data []byte) (ReviewConfig, error) {
	cfg := DefaultReviewConfig()
	if len(bytes.TrimSpace(data)) == 0 {
		return cfg, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			// Only comments or a document marker: no keys, so the defaults.
			return DefaultReviewConfig(), nil
		}
		return DefaultReviewConfig(), fmt.Errorf("review config: %w", err)
	}
	if cfg.BlockVerifyFacts < 0 || cfg.ReviewVerifyLeads < 0 {
		return DefaultReviewConfig(), fmt.Errorf("review config: thresholds cannot be negative")
	}
	return cfg, nil
}

// GuardFinding is one `guard diff` finding as the verdict reads it.
type GuardFinding struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"` // "warn" or "block"
	Message  string `json:"message"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
}

// VerdictInput is what the verdict is computed from. A nil Policy or Verify
// means that check did not run, which the reasons say.
type VerdictInput struct {
	Policy       *PolicyResult
	Guard        []GuardFinding
	Verify       *VerifyInput
	ChangedFiles []string
	Config       ReviewConfig
	// ApproximateImpact, when set, says why the impact is approximate (the
	// index was built at neither end of the range). The change goes to
	// REVIEW: the absence of findings rests on an index of other code.
	ApproximateImpact string
	// UntracedImpact, when set, says what of the change's impact could not be
	// traced (a file the index holds no symbol for, a schema change). The
	// change goes to REVIEW: nothing was found because nothing was looked at.
	UntracedImpact string
	// Compat is the compatibility verdict when compat ran; BREAKING and
	// RISKY go to REVIEW. Empty means compat did not run.
	Compat compat.Verdict
	// DownstreamRepos counts the estate members that depend on a contract
	// the change touches; any goes to REVIEW.
	DownstreamRepos int
}

// ComputeVerdict decides BLOCK, REVIEW or APPROVE. A BLOCK reason always
// wins. A change that touches only documentation and tests has no code
// impact and is APPROVE rather than REVIEW by default.
func ComputeVerdict(in VerdictInput) Verdict {
	cfg := in.Config
	var block, review []string

	if in.Policy != nil {
		errs, warns := 0, 0
		for _, v := range in.Policy.Violations {
			if v.Severity == "error" {
				errs++
			} else {
				warns++
			}
		}
		if errs > 0 && cfg.BlockOnPolicyErrors {
			block = append(block, fmt.Sprintf("policy: %d rule violation(s) of severity error", errs))
		}
		if (warns > 0 || (errs > 0 && !cfg.BlockOnPolicyErrors)) && cfg.ReviewOnWarnings {
			review = append(review, fmt.Sprintf("policy: %d warning(s)", warns+boolInt(!cfg.BlockOnPolicyErrors)*errs))
		}
	}

	gb, gw := 0, 0
	for _, f := range in.Guard {
		if f.Severity == "block" {
			gb++
		} else {
			gw++
		}
	}
	if gb > 0 && cfg.BlockOnGuard {
		block = append(block, fmt.Sprintf("guard: %d blocking finding(s)", gb))
	}
	if (gw > 0 || (gb > 0 && !cfg.BlockOnGuard)) && cfg.ReviewOnWarnings {
		review = append(review, fmt.Sprintf("guard: %d warning(s)", gw+boolInt(!cfg.BlockOnGuard)*gb))
	}

	if in.Verify != nil {
		if n := in.Verify.Facts(); cfg.BlockVerifyFacts > 0 && n >= cfg.BlockVerifyFacts {
			block = append(block, fmt.Sprintf("verify: %d fact(s), at or over the block threshold of %d", n, cfg.BlockVerifyFacts))
		}
		if n := in.Verify.Leads(); cfg.ReviewVerifyLeads > 0 && n >= cfg.ReviewVerifyLeads {
			review = append(review, fmt.Sprintf("verify: %d lead(s), at or over the review threshold of %d", n, cfg.ReviewVerifyLeads))
		}
		if in.Verify.Disposition == "unverified" {
			review = append(review, "verify: nothing was verified")
		}
	}

	if in.ApproximateImpact != "" {
		review = append(review, "impact: approximate, "+in.ApproximateImpact)
	}
	if in.UntracedImpact != "" {
		review = append(review, "impact: not traced, "+in.UntracedImpact)
	}
	if r := compatReason(in.Compat); r != "" {
		review = append(review, r)
	}
	if in.DownstreamRepos > 0 {
		review = append(review, fmt.Sprintf("downstream: %d repositor(ies) depend on a contract this change touches", in.DownstreamRepos))
	}

	if len(block) > 0 {
		return Verdict{Verdict: VerdictBlock, Reasons: append(block, review...)}
	}
	if !touchesCode(in.ChangedFiles) && len(in.ChangedFiles) > 0 {
		return Verdict{Verdict: VerdictApprove, Reasons: []string{"no code impact: only documentation and tests changed"}}
	}
	if len(review) > 0 {
		return Verdict{Verdict: VerdictReview, Reasons: review}
	}
	reasons := []string{"no blocking or review findings"}
	if in.Policy == nil {
		reasons = append(reasons, "not checked: policy is not declared")
	}
	if in.Verify == nil {
		reasons = append(reasons, "not checked: verify was not run")
	}
	return Verdict{Verdict: VerdictApprove, Reasons: reasons}
}

// compatReason is the REVIEW reason a compatibility verdict gives, or "".
func compatReason(v compat.Verdict) string {
	switch v {
	case compat.Breaking, compat.Risky:
		return "compat: " + string(v) + " change for the code that depends on it"
	}
	return ""
}

// ApplyCompat folds a compat report read beside a saved verdict into it: an
// APPROVE next to a BREAKING or RISKY compat card becomes REVIEW, so the
// comment never leads with APPROVE over a break. BLOCK and REVIEW keep their
// word and gain the reason.
func ApplyCompat(v Verdict, c *compat.Report) Verdict {
	if c == nil {
		return v
	}
	r := compatReason(c.Verdict)
	if r == "" {
		return v
	}
	out := Verdict{Verdict: v.Verdict, Reasons: append([]string{r}, v.Reasons...)}
	if out.Verdict == VerdictApprove {
		out.Verdict = VerdictReview
		out.Reasons = []string{r}
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// touchesCode says whether any changed path is neither documentation nor a
// test.
func touchesCode(files []string) bool {
	for _, f := range files {
		if !isDocOrTest(f) {
			return true
		}
	}
	return false
}

// testSQLDirs are the folders whose SQL is a test's own data. "test" and
// "tests" hold fixtures, and in some projects the migrations of a test
// database, so a path that names a migration is not taken for one.
var testSQLDirs = []string{"test", "tests", "__tests__"}

// migrationFile is how migration tools name a file: V12__add_users.sql,
// 0007_add_users.sql, 20240131120000-add-users.sql.
var migrationFile = regexp.MustCompile(`^(?:[vur]\d[\d._]*__|r__|\d{3,}[_.-])`)

// IsTestSQL reports whether the SQL file at p is a test's data and no
// migration. A migration is run wherever it is kept, so one in a tests folder
// is still a migration when a folder or its own name says so, as one named for a
// change to the schema does; only testdata
// never holds one that is run.
func IsTestSQL(p string) bool {
	p = strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	dirs := strings.Split(path.Dir(p), "/")
	if slices.Contains(dirs, "testdata") {
		return true
	}
	base := path.Base(p)
	for _, w := range []string{"migrat", "drop", "alter"} {
		if strings.Contains(base, w) {
			return false
		}
	}
	if migrationFile.MatchString(base) {
		return false
	}
	inTests := false
	for _, d := range dirs {
		if strings.Contains(d, "migrat") || d == "flyway" || d == "liquibase" || d == "alembic" || d == "changelog" {
			return false
		}
		inTests = inTests || slices.Contains(testSQLDirs, d)
	}
	return inTests
}

func isDocOrTest(p string) bool {
	p = strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	switch path.Ext(p) {
	case ".md", ".mdx", ".rst", ".adoc", ".txt":
		return true
	}
	base := path.Base(p)
	if strings.HasSuffix(base, ".sql") {
		return IsTestSQL(p)
	}
	if strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") || strings.HasPrefix(base, "test_") ||
		strings.HasSuffix(base, "_test.py") {
		return true
	}
	for _, seg := range strings.Split(path.Dir(p), "/") {
		switch seg {
		case "docs", "doc", "test", "tests", "__tests__", "testdata":
			return true
		}
	}
	return false
}

// Markdown is the verdict as the lines at the top of the pull-request comment.
func (v Verdict) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "**Verdict: %s**\n\n", v.Verdict)
	for _, r := range v.Reasons {
		fmt.Fprintf(&b, "- %s\n", inline(r))
	}
	b.WriteString("\n")
	return b.String()
}
