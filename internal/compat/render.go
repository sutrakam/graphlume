package compat

import (
	"fmt"
	"io"
	"strings"
)

func where(c Change) string {
	switch {
	case c.Path == "":
		return ""
	case c.Line > 0:
		return fmt.Sprintf("%s:%d", c.Path, c.Line)
	}
	return c.Path
}

func readersText(c Change) string {
	if len(c.Readers) == 0 {
		return ""
	}
	s := "still used by " + strings.Join(c.Readers, ", ")
	if c.ReadersCapped > 0 {
		s += fmt.Sprintf(" and %d more", c.ReadersCapped)
	}
	return s
}

// Render writes the human-readable report.
func Render(w io.Writer, r Report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d breaking, %d risky, %d safe\n", r.Verdict, r.Breaking, r.Risky, r.Safe)
	for _, c := range r.Changes {
		fmt.Fprintf(&b, "\n%s  %s\n  %s\n", c.Verdict, c.Subject, c.Message)
		if loc := where(c); loc != "" {
			fmt.Fprintf(&b, "  at %s\n", loc)
		}
		if rt := readersText(c); rt != "" {
			fmt.Fprintf(&b, "  %s\n", rt)
		}
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "\nnote: %s\n", n)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// Changelog renders the changes as release notes, grouped by verdict.
func Changelog(r Report) string {
	var b strings.Builder
	groups := []struct {
		v     Verdict
		title string
	}{{Breaking, "Breaking changes"}, {Risky, "Changes to review"}, {Safe, "Additions and compatible changes"}}
	for _, g := range groups {
		var lines []string
		for _, c := range r.Changes {
			if c.Verdict != g.v {
				continue
			}
			line := fmt.Sprintf("- %s: %s", c.Subject, c.Message)
			if rt := readersText(c); rt != "" {
				line += " (" + rt + ")"
			}
			lines = append(lines, line)
		}
		if len(lines) == 0 {
			continue
		}
		fmt.Fprintf(&b, "## %s\n\n%s\n\n", g.title, strings.Join(lines, "\n"))
	}
	if b.Len() == 0 {
		return "No contract changes.\n"
	}
	return b.String()
}
