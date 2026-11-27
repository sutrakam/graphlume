package report

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/verify"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// VerifyInput is `graphlume --json verify` output: the report, the change set
// it was asked about and the commands that run the tests found reaching it.
type VerifyInput struct {
	verify.Report
	ChangedFiles []string `json:"changed_files"`
	// TestPlan is nil when the output carried none (an older GraphLume),
	// which the comment says rather than reading it as "no tests".
	TestPlan *tests.TestPlan `json:"test_plan"`
}

// maxCommandChars bounds one test command in the comment. A longer one is
// left out and counted, never cut: a cut command runs the wrong tests.
const maxCommandChars = 2000

// verifySummary is the summary-table row: the disposition and the counts it
// rests on, as raw factors.
func verifySummary(v *VerifyInput) string {
	if v == nil {
		return "not run"
	}
	s := fmt.Sprintf("**%s**: %d fact(s), %d lead(s)", inline(orUnknown(string(v.Disposition))), v.Facts(), v.Leads())
	if n := len(v.Unknowns); n > 0 {
		s += fmt.Sprintf(", %d unknown(s)", n)
	}
	return s
}

// verifySection groups the findings of one kind or more under a heading.
type verifySection struct {
	title string
	kinds []verify.Kind
}

// verifySections is the render order. Kinds not named here are listed under
// "Other findings", so a finding is never dropped for being of a new kind.
func verifySections() []verifySection {
	return []verifySection{
		{"Broken callers", []verify.Kind{verify.KindBrokenCaller}},
		{"New database writes", []verify.Kind{verify.KindNewTableWrite}},
		{"New configuration keys", []verify.Kind{verify.KindNewConfigKey}},
		{"Untested changed symbols", []verify.Kind{verify.KindUntestedChange}},
		{"Policy violations and credential files", []verify.Kind{verify.KindPolicyViolation, verify.KindSecretPath}},
	}
}

// writeVerify renders the verify results: each finding with its standing,
// confidence and evidence, the changed files that are hotspots, and the
// commands that run the tests found. Raw factors only: nothing is scored or
// weighed, and nothing here calls anything.
func writeVerify(b *strings.Builder, v *VerifyInput, hot *hotspots.Report, im *impact.DiffReport, rows int) {
	if v == nil {
		if hot != nil {
			writeChangedHotspots(b, hot, changedFilesOf(nil, im), rows)
		}
		return
	}
	b.WriteString("\n### Change checks\n\n")
	fmt.Fprintf(b, "_`graphlume verify` over %d changed file(s). A FACT rests on a compiler-proven (exact) relationship "+
		"or on the path itself; a LEAD on an inferred one, which may be wrong._\n", v.Checked.ChangedFiles)

	named := map[verify.Kind]bool{}
	commits := hotspotCommits(hot)
	for _, sec := range verifySections() {
		var fs []verify.Finding
		for _, k := range sec.kinds {
			named[k] = true
		}
		for _, f := range v.Findings {
			for _, k := range sec.kinds {
				if f.Kind == k {
					fs = append(fs, f)
				}
			}
		}
		if len(fs) == 0 {
			continue
		}
		fmt.Fprintf(b, "\n#### %s\n\n", sec.title)
		switch sec.kinds[0] {
		case verify.KindBrokenCaller:
			fmt.Fprintf(b, "_By the confidence of the call: %s._\n\n", confidenceCounts(fs))
			b.WriteString("| Standing | Confidence | Caller | File | Evidence |\n|---|---|---|---|---|\n")
			writeFindingRows(b, fs, rows, func(f verify.Finding) string {
				return fmt.Sprintf("| %s | %s | %s | %s | %s |", standingLabel(f.Standing), inline(string(f.Confidence)),
					inline(f.Symbol), inline(f.Path), inline(f.Evidence))
			})
		case verify.KindNewTableWrite:
			b.WriteString("| Writer | File | Confidence | Evidence |\n|---|---|---|---|\n")
			writeFindingRows(b, fs, rows, func(f verify.Finding) string {
				who := inline(f.Symbol)
				if f.Symbol == "" {
					who = "file level"
				}
				return fmt.Sprintf("| %s | %s | %s | %s |", who, inline(f.Path), inline(string(f.Confidence)), inline(f.Evidence))
			})
		case verify.KindNewConfigKey:
			b.WriteString("| Key | File | Evidence |\n|---|---|---|\n")
			writeFindingRows(b, fs, rows, func(f verify.Finding) string {
				return fmt.Sprintf("| %s | %s | %s |", inline(f.Symbol), inline(f.Path), inline(f.Evidence))
			})
		case verify.KindUntestedChange:
			if hot != nil {
				b.WriteString("| Symbol | File | File commits | Evidence |\n|---|---|---|---|\n")
			} else {
				b.WriteString("| Symbol | File | Evidence |\n|---|---|---|\n")
			}
			writeFindingRows(b, fs, rows, func(f verify.Finding) string {
				if hot == nil {
					return fmt.Sprintf("| %s | %s | %s |", inline(f.Symbol), inline(f.Path), inline(f.Evidence))
				}
				n := ""
				if c, ok := commits[cleanPath(f.Path)]; ok {
					n = fmt.Sprint(c)
				}
				return fmt.Sprintf("| %s | %s | %s | %s |", inline(f.Symbol), inline(f.Path), n, inline(f.Evidence))
			})
			if hot != nil {
				fmt.Fprintf(b, "\n_File commits: commits touching the file in the last %d read, shown when the file is among "+
					"the %d hotspots listed; empty otherwise._\n", hot.CommitsRead, len(hot.Hotspots))
			}
		default:
			b.WriteString("| Standing | Kind | Location | Finding |\n|---|---|---|---|\n")
			writeFindingRows(b, fs, rows, func(f verify.Finding) string {
				return fmt.Sprintf("| %s | %s | %s | %s |", standingLabel(f.Standing), inline(string(f.Kind)),
					inline(f.Path), inline(f.Summary))
			})
		}
	}

	var other []verify.Finding
	for _, f := range v.Findings {
		if !named[f.Kind] {
			other = append(other, f)
		}
	}
	if len(other) > 0 {
		b.WriteString("\n#### Other findings\n\n")
		for i, f := range other {
			if i == rows {
				fmt.Fprintf(b, "- _…and %d more._\n", len(other)-rows)
				break
			}
			fmt.Fprintf(b, "- **%s** %s: %s\n", standingLabel(f.Standing), inline(string(f.Kind)), inline(f.Summary))
		}
	}

	if hot != nil {
		writeChangedHotspots(b, hot, changedFilesOf(v, im), rows)
	}
	writeTestCommands(b, v.TestPlan, rows)

	if len(v.Excluded) > 0 || len(v.Unknowns) > 0 {
		b.WriteString("\n#### Not checked\n\n")
		for _, e := range v.Excluded {
			fmt.Fprintf(b, "- %s (%d)\n", inline(e.Reason), e.Count)
		}
		for i, u := range v.Unknowns {
			if i == rows {
				fmt.Fprintf(b, "- _…and %d more._\n", len(v.Unknowns)-rows)
				break
			}
			fmt.Fprintf(b, "- %s\n", inline(u))
		}
	}
}

func writeFindingRows(b *strings.Builder, fs []verify.Finding, rows int, row func(verify.Finding) string) {
	for i, f := range fs {
		if i == rows {
			fmt.Fprintf(b, "\n_…and %d more._\n", len(fs)-rows)
			return
		}
		b.WriteString(row(f) + "\n")
	}
}

// standingLabel names the two standings and marks anything else, which can
// only come from hand-edited JSON, without echoing it.
func standingLabel(s verify.Standing) string {
	switch s {
	case verify.StandingFact:
		return "FACT"
	case verify.StandingLead:
		return "LEAD"
	default:
		return "unlabelled"
	}
}

// confidenceCounts counts findings per tier, strongest first. Only the four
// tiers are named; any other value is counted as unlabelled, never echoed.
func confidenceCounts(fs []verify.Finding) string {
	counts := map[model.Confidence]int{}
	for _, f := range fs {
		counts[f.Confidence]++
	}
	parts := make([]string, 0, 5)
	rest := len(fs)
	for _, c := range confidenceTiers() {
		n := counts[c]
		rest -= n
		if c == model.ConfidenceLow && n == 0 {
			continue
		}
		label := string(c)
		if c == model.ConfidenceExact {
			label = "exact (compiler-proven)"
		}
		parts = append(parts, fmt.Sprintf("%s %d", label, n))
	}
	if rest > 0 {
		parts = append(parts, fmt.Sprintf("unlabelled %d", rest))
	}
	return strings.Join(parts, ", ")
}

// changedFilesOf is the change set in the index's path space: verify's, or
// failing that the diff impact read, with the index root's prefix removed.
func changedFilesOf(v *VerifyInput, im *impact.DiffReport) []string {
	var out []string
	switch {
	case v != nil:
		for _, p := range v.ChangedFiles {
			out = append(out, cleanPath(p))
		}
	case im != nil:
		prefix := strings.TrimSuffix(cleanPath(im.IndexRootPrefix), "/")
		for _, p := range im.ChangedFiles {
			p = cleanPath(p)
			if prefix != "" {
				rel, ok := strings.CutPrefix(p, prefix+"/")
				if !ok {
					continue
				}
				p = rel
			}
			out = append(out, p)
		}
	}
	return out
}

func cleanPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if p == "" {
		return ""
	}
	return strings.TrimPrefix(path.Clean(p), "./")
}

func hotspotCommits(hot *hotspots.Report) map[string]int {
	if hot == nil {
		return nil
	}
	m := make(map[string]int, len(hot.Hotspots))
	for _, h := range hot.Hotspots {
		m[cleanPath(h.Path)] = h.Commits
	}
	return m
}

// writeChangedHotspots lists the changed files among the hotspots, with the
// factors the ranking is made from and not the score it makes of them: the
// score is relative to one repository and one window.
func writeChangedHotspots(b *strings.Builder, hot *hotspots.Report, changed []string, rows int) {
	in := map[string]bool{}
	for _, p := range changed {
		in[p] = true
	}
	var hs []hotspots.Hotspot
	for _, h := range hot.Hotspots {
		if in[cleanPath(h.Path)] {
			hs = append(hs, h)
		}
	}
	if len(hs) == 0 {
		return
	}
	sort.SliceStable(hs, func(i, j int) bool {
		if hs[i].Commits != hs[j].Commits {
			return hs[i].Commits > hs[j].Commits
		}
		return hs[i].Path < hs[j].Path
	})
	b.WriteString("\n#### Changed hotspots\n\n| File | Commits | Size (bytes) | Symbols | Inbound relationships |\n|---|---|---|---|---|\n")
	for i, h := range hs {
		if i == rows {
			fmt.Fprintf(b, "\n_…and %d more._\n", len(hs)-rows)
			break
		}
		fmt.Fprintf(b, "| %s | %d | %d | %d | %d |\n", inline(h.Path), h.Commits, h.Size, h.Symbols, h.Dependents)
	}
	note := fmt.Sprintf("Changed files among the %d hotspots of the last %d commit(s) read", len(hot.Hotspots), hot.CommitsRead)
	switch {
	case hot.ShallowClone:
		note += "; the clone is shallow, so that is all the history it holds"
	case hot.Partial:
		note += "; the walk stopped at its time budget"
	}
	fmt.Fprintf(b, "\n_%s._\n", note)
}

// writeTestCommands renders the plan as one shell block, each command under
// a comment naming the signal that found its tests and their weakest
// confidence.
func writeTestCommands(b *strings.Builder, plan *tests.TestPlan, rows int) {
	b.WriteString("\n#### Tests to run\n\n")
	if plan == nil {
		b.WriteString("_Not computed: this verify output carries no test plan._\n")
		return
	}
	var lines []string
	long := 0
	for _, c := range plan.Commands {
		cmd := flatten(c.Command)
		if c.Dir != "" && c.Dir != "." {
			cmd = "(cd " + shellWord(flatten(c.Dir)) + " && " + cmd + ")"
		}
		if len(cmd) > maxCommandChars {
			long++
			continue
		}
		lines = append(lines, fmt.Sprintf("# %d test(s), found by %s, confidence %s", len(c.Tests),
			flatten(string(c.Signal)), flatten(string(c.Confidence))), cmd)
	}
	shown := len(lines) / 2
	if shown > rows {
		lines = lines[:2*rows]
	}
	if len(lines) == 0 && len(plan.Unplanned) == 0 && long == 0 {
		b.WriteString("_The index found no test reaching the changed definitions. That is unresolved, not proof that none does._\n")
	}
	if len(lines) > 0 {
		fence := fenceFor(lines)
		b.WriteString(fence + "sh\n" + strings.Join(lines, "\n") + "\n" + fence + "\n")
	}
	if shown > rows {
		fmt.Fprintf(b, "\n_…and %d more command(s)._\n", shown-rows)
	}
	if long > 0 {
		fmt.Fprintf(b, "\n_%d command(s) longer than %d characters are left out; run `graphlume verify` for them._\n", long, maxCommandChars)
	}
	if n := len(plan.Unplanned); n > 0 {
		fmt.Fprintf(b, "\n_%d test(s) found have no command written for them; `graphlume verify` names them and why._\n", n)
	}
	b.WriteString("\n_Tests this change added or edited are not listed; run them by name._\n")
}

// flatten keeps a command on one line.
func flatten(s string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
}

// shellWord quotes a directory for the shell when it needs it.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// fenceFor returns a backtick fence longer than any backtick run in lines,
// so no content can close the block early.
func fenceFor(lines []string) string {
	longest := 0
	for _, l := range lines {
		run := 0
		for _, r := range l {
			if r == '`' {
				run++
				if run > longest {
					longest = run
				}
			} else {
				run = 0
			}
		}
	}
	n := 3
	if longest >= n {
		n = longest + 1
	}
	return strings.Repeat("`", n)
}

// openFence returns the fence of a code block left open at the end of s, or
// "" when every block is closed.
func openFence(s string) string {
	open := ""
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimLeft(line, " ")
		if !strings.HasPrefix(t, "```") {
			continue
		}
		run := len(t) - len(strings.TrimLeft(t, "`"))
		fence := strings.Repeat("`", run)
		switch {
		case open == "":
			open = fence
		case fence == open && strings.TrimSpace(t) == fence:
			open = ""
		}
	}
	return open
}
