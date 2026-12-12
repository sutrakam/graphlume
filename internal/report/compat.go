package report

import (
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/compat"
)

// CompatFindings turns the BREAKING and RISKY changes into SARIF findings.
// SAFE changes are not findings.
func CompatFindings(r compat.Report) []Finding {
	var out []Finding
	for _, c := range r.Changes {
		if c.Verdict == compat.Safe {
			continue
		}
		sev := "medium"
		if c.Verdict == compat.Breaking {
			sev = "high"
		}
		msg := fmt.Sprintf("%s: %s: %s", c.Verdict, c.Subject, c.Message)
		if len(c.Readers) > 0 {
			msg += " Still used by " + strings.Join(c.Readers, ", ") + "."
		}
		out = append(out, Finding{
			RuleID:          "compat." + string(c.Rule),
			RuleDescription: "A " + string(c.Rule) + " contract changed in a way consumers may notice",
			Severity:        sev,
			Message:         msg,
			Path:            c.Path,
			Line:            c.Line,
			Confidence:      "high",
		})
	}
	return out
}

func compatSummary(r *compat.Report) string {
	if r == nil {
		return "not run"
	}
	if len(r.Changes) == 0 {
		return "no contract changes"
	}
	return fmt.Sprintf("%s: %d breaking, %d risky, %d safe", r.Verdict, r.Breaking, r.Risky, r.Safe)
}

func writeCompat(b *strings.Builder, r *compat.Report, rows int) {
	if r == nil || r.Breaking+r.Risky == 0 {
		return
	}
	b.WriteString("\n### Compatibility\n\n| Verdict | Change | Why | Location | Still used by |\n|---|---|---|---|---|\n")
	n := 0
	for _, c := range r.Changes {
		if c.Verdict == compat.Safe {
			continue
		}
		if n == rows {
			fmt.Fprintf(b, "\n_…and %d more._\n", r.Breaking+r.Risky-rows)
			break
		}
		n++
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n", c.Verdict, inline(c.Subject), inline(c.Message), loc(c.Path, c.Line), inline(strings.Join(c.Readers, ", ")))
	}
}
