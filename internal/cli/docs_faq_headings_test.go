package cli

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// An answer engine quotes a FAQ heading without the page around it, so a
// question that leans on a pronoun says nothing on its own: "When is it not
// worth it?" names no product, while "When is GraphLume not worth using?"
// does. faqHeadingProblems lists the "## " question headings of md that start
// with "it", "this" or "does it", or use the word "it" anywhere. Code spans
// and fenced blocks are skipped.
func faqHeadingProblems(name, md string) []string {
	itWord := regexp.MustCompile(`(?i)\bit\b`)
	codeSpan := regexp.MustCompile("`[^`]*`")
	var out []string
	inFence := false
	for i, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(line, "## ") {
			continue
		}
		heading := strings.TrimSpace(strings.TrimPrefix(line, "## "))
		text := strings.ToLower(codeSpan.ReplaceAllString(heading, ""))
		words := strings.Fields(text)
		if len(words) == 0 {
			continue
		}
		where := fmt.Sprintf("%s:%d: %q", name, i+1, heading)
		switch {
		case words[0] == "it" || words[0] == "this" || strings.HasPrefix(text, "does it "):
			out = append(out, where+" starts with a pronoun; name GraphLume or the thing asked about")
		case itWord.MatchString(text):
			out = append(out, where+" uses \"it\"; name GraphLume or the thing asked about")
		}
	}
	return out
}

func TestFAQHeadingLint(t *testing.T) {
	parallelTest(t)
	for name, c := range map[string]struct {
		md  string
		bad int
	}{
		"pronoun inside":       {"## When is it not worth it?", 1},
		"starts with this":     {"## This is slow, why?", 1},
		"does it":              {"## Does it run on Windows?", 1},
		"names the product":    {"## Is GraphLume deterministic, and how would I know?", 0},
		"git is not it":        {"## Is Git required?", 0},
		"code span skipped":    {"## What does `it` print?", 0},
		"fenced block skipped": {"```\n## does it\n```", 0},
		"subheading ignored":   {"### Is it fast?", 0},
	} {
		if got := faqHeadingProblems("x.md", c.md); len(got) != c.bad {
			t.Errorf("%s: %d problems, want %d: %v", name, len(got), c.bad, got)
		}
	}
}

// TestFAQHeadingsStandAlone runs the lint on docs/FAQ.md.
func TestFAQHeadingsStandAlone(t *testing.T) {
	parallelTest(t)
	for _, p := range faqHeadingProblems("docs/FAQ.md", repoFile(t, "docs/FAQ.md")) {
		t.Error(p)
	}
}
