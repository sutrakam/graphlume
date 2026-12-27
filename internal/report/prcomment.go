package report

import (
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/capability/architecture"
	"github.com/sutrakam/graphlume/internal/capability/hotspots"
	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/capability/missed"
	"github.com/sutrakam/graphlume/internal/compat"
	"github.com/sutrakam/graphlume/pkg/model"
)

// PRMarker identifies GraphLume's comment so CI updates it instead of adding a
// new one on every push.
const PRMarker = "<!-- graphlume:pr-report -->"

// LegacyPRMarker is preserved for backward-compatibility with older CI workflows.
const LegacyPRMarker = "<!-- graphlume:pr-report -->"

// DefaultPRRows bounds each table. GitHub truncates comments past 65,536
// characters, and a comment cut off mid-table hides exactly the rows at the end.
const DefaultPRRows = 20

// MaxPRCommentChars caps the whole comment body, below GitHub's 65,536 limit.
const MaxPRCommentChars = 60000

const prTruncatedNote = "\n\n_Report truncated to fit GitHub's comment limit; run `graphlume impact`, `graphlume arch` and `graphlume blindspots` for the full results._\n"

const prFooter = "\n---\n<sub>Reported by [GraphLume](https://github.com/sutrakam/graphlume) — Deterministic code intelligence for engineers & agents. Local-first, offline, and verifiable.</sub>\n"

// PRInput holds whichever reports CI produced. A nil report renders as
// "not run", never as zero findings.
type PRInput struct {
	Impact *impact.DiffReport   `json:"impact"`
	Missed *missed.Report       `json:"blindspots"`
	Arch   *architecture.Report `json:"arch"`
	// Policy is the outcome of the policy: block; nil when the repository has
	// none, in which case the comment has no policy row at all rather than a
	// row claiming a pass.
	Policy *PolicyResult `json:"policy"`
	// Verify is `graphlume --json verify` over the same change, and Hotspots
	// `graphlume --json hotspots`; either nil renders as not run.
	Verify   *VerifyInput     `json:"verify"`
	Hotspots *hotspots.Report `json:"hotspots"`
	// Verdict is the overall BLOCK, REVIEW or APPROVE; nil renders nothing.
	Verdict *Verdict `json:"verdict"`
	// Compat is `graphlume --json compat`; nil renders as not run.
	Compat *compat.Report `json:"compat"`
	// Overlap is `graphlume --json overlap`: other open pull requests that
	// change the same symbols or their direct callers and callees. nil, or
	// no overlap, renders nothing.
	Overlap *OverlapReport `json:"overlap"`
	// MaxRows bounds the comment's tables; it is not part of the report.
	MaxRows int `json:"-"`
}

// PolicyResult is the policy outcome in the shape the comment needs. It is
// declared here, rather than importing the evaluator, so this package stays
// pure transformation over plain data.
type PolicyResult struct {
	Evaluated  []string          `json:"evaluated"`
	Violations []PolicyViolation `json:"violations"`
	Notes      []string          `json:"notes"`
}

// PolicyViolation is one broken policy rule.
type PolicyViolation struct {
	RuleID     string `json:"rule_id"`
	Severity   string `json:"severity"` // "error" or "warning"
	Message    string `json:"message"`
	Path       string `json:"path"`
	Line       int    `json:"line"`
	Confidence string `json:"confidence"`
}

// RenderPR returns the Markdown body of the pull-request comment.
func RenderPR(in PRInput) string {
	rows := in.MaxRows
	if rows <= 0 {
		rows = DefaultPRRows
	}
	var b strings.Builder
	b.WriteString(PRMarker + "\n## GraphLume change-safety report\n\n")
	if in.Verdict != nil {
		b.WriteString(in.Verdict.Markdown())
	}
	if in.Impact != nil && !in.Impact.RevisionMatchesRange {
		fmt.Fprintf(&b, "> **Stale index.** The index was built at %s, which is neither end of %s..%s. "+
			"The results below describe that revision.\n\n",
			inline(orUnknown(in.Impact.IndexedRevision)), inline(in.Impact.BaseRev), inline(in.Impact.HeadRev))
	}
	b.WriteString("| Check | Result |\n|---|---|\n")
	fmt.Fprintf(&b, "| Blast radius | %s |\n", impactSummary(in.Impact))
	fmt.Fprintf(&b, "| Change checks | %s |\n", verifySummary(in.Verify))
	fmt.Fprintf(&b, "| Architecture | %s |\n", archSummary(in.Arch))
	fmt.Fprintf(&b, "| Blindspots | %s |\n", missedSummary(in.Missed))
	if in.Policy != nil {
		fmt.Fprintf(&b, "| Policy | %s |\n", policySummary(in.Policy))
	}
	if in.Compat != nil {
		fmt.Fprintf(&b, "| Compatibility | %s |\n", compatSummary(in.Compat))
	}
	writeConfidence(&b, in.Impact)
	writeImpact(&b, in.Impact, rows)
	writeVerify(&b, in.Verify, in.Hotspots, in.Impact, rows)
	writeArch(&b, in.Arch, rows)
	writeMissed(&b, in.Missed, rows)
	writePolicy(&b, in.Policy, rows)
	writeCompat(&b, in.Compat, rows)
	writeOverlap(&b, in.Overlap, rows)
	b.WriteString(prFooter)
	out := b.String()
	if len(out) > MaxPRCommentChars {
		out = truncatePR(out)
	}
	return out
}

// truncatePR cuts the body at the last line break that fits, and closes a
// code block the cut left open so the note after it is not read as code.
func truncatePR(out string) string {
	cut := out[:MaxPRCommentChars]
	if i := strings.LastIndex(cut, "\n"); i >= 0 {
		cut = cut[:i]
	}
	if fence := openFence(cut); fence != "" {
		limit := MaxPRCommentChars - len(fence) - 1
		if len(cut) > limit {
			cut = cut[:limit]
		}
		if i := strings.LastIndex(cut, "\n"); i >= 0 {
			cut = cut[:i]
		}
		if openFence(cut) == fence {
			cut += "\n" + fence
		}
	}
	return cut + prTruncatedNote
}

func impactSummary(r *impact.DiffReport) string {
	if r == nil {
		return "not run"
	}
	// An unknown level carries no score: the sum is over the callers that were
	// bound, and for this change they could not be. See impact.Risk.Undetermined.
	s := fmt.Sprintf("**%s** risk (%d/100): %d symbols reached from %d changed symbols",
		inline(r.Risk.Level), r.Risk.Score, r.TotalReached(), r.SeedsFound)
	switch {
	case r.Risk.Level == impact.LevelNone:
		s = "**none** risk"
		if len(r.Risk.Factors) > 0 { // two causes give this level; the factor names the one
			s += ": " + inline(r.Risk.Factors[0].Detail)
		}
	case r.Risk.Level == impact.LevelUnknown && r.SeedsFound == 0:
		s = fmt.Sprintf("**unknown** risk (%s): %d changed files", inline(r.Risk.Undetermined), len(r.ChangedFiles))
	case r.Risk.Level == impact.LevelUnknown:
		s = fmt.Sprintf("**unknown** risk (the callers of a changed symbol could not be determined): "+
			"%d symbols reached from %d changed symbols", r.TotalReached(), r.SeedsFound)
	}
	if mix := blastConfidenceOf(r); mix.total > 0 {
		s += "; " + mix.summary()
	}
	if r.Truncated {
		s += " (truncated: " + inline(r.TruncatedReason) + ")"
	}
	return s
}

// blastConfidence counts the blast radius by how strongly each symbol's
// reachability is believed (impact.Impacted.Confidence, the minimum along the
// path). It answers "how much of this list is proven".
//
// Dispatch rows are not counted: they are a different claim (the runtime MAY
// execute this), DiffReport keeps them apart, and folding them in would let an
// unproven claim dilute a proven share.
//
// Only the four known tiers get their own bucket. Any other value (the
// confidence strings come from JSON input) lands in "unlabelled" and is never
// echoed, so untrusted text cannot reach the output through this path.
type blastConfidence struct {
	total  int
	counts map[model.Confidence]int
}

func blastConfidenceOf(r *impact.DiffReport) blastConfidence {
	m := blastConfidence{total: len(r.Impacted), counts: make(map[model.Confidence]int, 4)}
	for _, s := range r.Impacted {
		m.counts[s.Confidence]++
	}
	return m
}

// confidenceTiers is the render order, strongest first.
func confidenceTiers() []model.Confidence {
	return []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}
}

// share rounds n/total to a whole percent, half up, so 2 of 3 reads 67%.
func (m blastConfidence) share(n int) int {
	if m.total == 0 {
		return 0
	}
	return (n*100 + m.total/2) / m.total
}

// unlabelled counts rows whose confidence is not a recognised tier. Shown, not
// dropped, so shares that do not reach 100% say why.
func (m blastConfidence) unlabelled() int {
	n := m.total
	for _, c := range confidenceTiers() {
		n -= m.counts[c]
	}
	return n
}

// summary is the one-line form for the summary row. Low is named only when
// present: a walk whose floor excluded it must not show a measured-looking 0%.
func (m blastConfidence) summary() string {
	parts := []string{
		fmt.Sprintf("%d%% exact", m.share(m.counts[model.ConfidenceExact])),
		fmt.Sprintf("%d%% high", m.share(m.counts[model.ConfidenceHigh])),
		fmt.Sprintf("%d%% medium", m.share(m.counts[model.ConfidenceMedium])),
	}
	if n := m.counts[model.ConfidenceLow]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d%% low", m.share(n)))
	}
	return strings.Join(parts, ", ")
}

// writeConfidence renders the breakdown table. Nothing when impact did not run
// or reached nothing: the summary row already says which.
func writeConfidence(b *strings.Builder, r *impact.DiffReport) {
	if r == nil {
		return
	}
	m := blastConfidenceOf(r)
	if m.total == 0 {
		return
	}
	b.WriteString("\n### How much of the blast radius is proven\n\n| Confidence | Symbols | Share |\n|---|---|---|\n")
	for _, c := range confidenceTiers() {
		n := m.counts[c]
		if c == model.ConfidenceLow && n == 0 {
			continue
		}
		label := string(c)
		if c == model.ConfidenceExact {
			label = "exact (compiler-proven)"
		}
		fmt.Fprintf(b, "| %s | %d | %d%% |\n", label, n, m.share(n))
	}
	if n := m.unlabelled(); n > 0 {
		fmt.Fprintf(b, "| unlabelled | %d | %d%% |\n", n, m.share(n))
	}
	fmt.Fprintf(b, "\n_Shares are of the %d symbols reached through recorded references, rounded to whole percent", m.total)
	if n := len(r.Dispatch); n > 0 {
		fmt.Fprintf(b, "; %d reached only through interface dispatch are not counted", n)
	}
	b.WriteString("._\n")
	if m.counts[model.ConfidenceExact] == 0 {
		b.WriteString("\n_No part of this blast radius is compiler-proven. Set `GRAPHLUME_ACCURACY: auto` in the gate workflow, " +
			"or import a SCIP index with `graphlume scip import`, to prove it._\n")
	}
}

func archSummary(r *architecture.Report) string {
	if r == nil {
		return "not run"
	}
	if r.RulesEvaluated == 0 && len(r.DataViolations) == 0 && len(r.DataPaths) == 0 {
		return "no rules declared"
	}
	s := fmt.Sprintf("%d rule violations, %d data-rule violations", len(r.Violations), len(r.DataViolations))
	if worst := r.HighestSeverity(); worst != "" {
		s += ", worst " + inline(worst)
	}
	return s
}

func policyCounts(r *PolicyResult) (errs, warns int) {
	for _, v := range r.Violations {
		if v.Severity == "warning" {
			warns++
		} else {
			errs++
		}
	}
	return errs, warns
}

func policySummary(r *PolicyResult) string {
	if len(r.Evaluated) == 0 {
		return "no rules evaluated"
	}
	errs, warns := policyCounts(r)
	verdict := "passed"
	if errs > 0 {
		verdict = "failed"
	}
	return fmt.Sprintf("%s: %d error(s), %d warning(s)", verdict, errs, warns)
}

func missedSummary(r *missed.Report) string {
	if r == nil {
		return "not run"
	}
	high := 0
	for _, bs := range r.Blindspots {
		if bs.Severity == "high" {
			high++
		}
	}
	return fmt.Sprintf("%d (%d high)", len(r.Blindspots), high)
}

func writeImpact(b *strings.Builder, r *impact.DiffReport, rows int) {
	if r == nil || (len(r.Impacted) == 0 && len(r.Unknown) == 0 && len(r.Dispatch) == 0) {
		return
	}
	if len(r.Impacted) > 0 {
		b.WriteString("\n### Blast radius\n\n| Symbol | File | Depth | Confidence |\n|---|---|---|---|\n")
		for i, s := range r.Impacted {
			if i == rows {
				fmt.Fprintf(b, "\n_…and %d more._\n", len(r.Impacted)-rows)
				break
			}
			fmt.Fprintf(b, "| %s | %s | %d | %s |\n", inline(s.Name), inline(s.FilePath), s.Depth, inline(fmt.Sprint(s.Confidence)))
		}
	}
	if n := len(r.Dispatch); n > 0 {
		if len(r.Impacted) == 0 {
			b.WriteString("\n### Blast radius\n")
		}
		fmt.Fprintf(b, "\n_%d more reached only through interface dispatch (not listed)._\n", n)
	}
	if len(r.Unknown) > 0 {
		b.WriteString("\n#### Could not determine\n\n")
		for i, u := range r.Unknown {
			if i == rows {
				fmt.Fprintf(b, "- _…and %d more._\n", len(r.Unknown)-rows)
				break
			}
			fmt.Fprintf(b, "- **%s**: %s\n", inline(fmt.Sprint(u.Kind)), inline(u.Detail))
		}
	}
}

func writeArch(b *strings.Builder, r *architecture.Report, rows int) {
	if r == nil || (len(r.Violations) == 0 && len(r.DataViolations) == 0) {
		return
	}
	b.WriteString("\n### Architecture\n\n")
	if len(r.Violations) > 0 {
		b.WriteString("| Rule | Severity | From → To | Location | Confidence |\n|---|---|---|---|---|\n")
		for i, v := range r.Violations {
			if i == rows {
				fmt.Fprintf(b, "\n_…and %d more._\n", len(r.Violations)-rows)
				break
			}
			fmt.Fprintf(b, "| %s | %s | %s → %s | %s | %s |\n", inline(ruleOrUnnamed(v.RuleID)), inline(v.Severity),
				inline(v.From), inline(v.To), loc(v.FilePath, v.Line), inline(v.Confidence))
		}
	}
	if len(r.DataViolations) > 0 {
		b.WriteString("\n#### Data-rule violations\n\n")
	}
	for i, v := range r.DataViolations {
		if i == rows {
			fmt.Fprintf(b, "- _…and %d more data-rule violations._\n", len(r.DataViolations)-rows)
			break
		}
		fmt.Fprintf(b, "- %s\n", inline(v.String()))
	}
}

func writePolicy(b *strings.Builder, r *PolicyResult, rows int) {
	if r == nil || (len(r.Violations) == 0 && len(r.Notes) == 0) {
		return
	}
	b.WriteString("\n### Policy\n\n")
	if len(r.Violations) > 0 {
		b.WriteString("| Severity | Rule | Violation | Location | Confidence |\n|---|---|---|---|---|\n")
		for i, v := range r.Violations {
			if i == rows {
				fmt.Fprintf(b, "\n_…and %d more._\n", len(r.Violations)-rows)
				break
			}
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n", inline(v.Severity), inline(v.RuleID),
				inline(v.Message), loc(v.Path, v.Line), inline(v.Confidence))
		}
	}
	for _, n := range r.Notes {
		fmt.Fprintf(b, "\n_%s_\n", inline(n))
	}
}

func writeMissed(b *strings.Builder, r *missed.Report, rows int) {
	if r == nil || len(r.Blindspots) == 0 {
		return
	}
	b.WriteString("\n### Blindspots\n\n| Severity | Kind | Target | Location |\n|---|---|---|---|\n")
	for i, bs := range r.Blindspots {
		if i == rows {
			fmt.Fprintf(b, "\n_…and %d more._\n", len(r.Blindspots)-rows)
			break
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s |\n", inline(bs.Severity), inline(string(bs.Kind)), inline(bs.Target), loc(bs.Path, bs.Line))
	}
}

// maxInlineRunes caps one untrusted field so it cannot crowd out other sections.
const maxInlineRunes = 500

// inline makes untrusted text inert in Markdown: line breaks become spaces,
// HTML and mentions are entity-escaped, and Markdown syntax is backslash-escaped.
func inline(s string) string {
	s = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
	if rs := []rune(s); len(rs) > maxInlineRunes {
		s = string(rs[:maxInlineRunes]) + "…"
	}
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '@':
			b.WriteString("&#64;\u200b")
		case '\\', '|', '`', '*', '_', '[', ']', '(', ')', '!', '#', '~':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	// Break bare-URL autolinking.
	return strings.NewReplacer("://", ":&#47;&#47;", "www.", "www&#46;").Replace(b.String())
}

func loc(path string, line int) string {
	switch {
	case path == "":
		return ""
	case line > 0:
		return fmt.Sprintf("%s:%d", inline(path), line)
	default:
		return inline(path)
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
