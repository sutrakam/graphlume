package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// lateText is an index whose text check never answers within its time budget.
type lateText struct{ *registry.Registry }

func (lateText) UnrecordedMentions(ctx context.Context, _ int64, _ string, _ []registry.DefSpan) (registry.UnrecordedMentions, error) {
	<-ctx.Done()
	return registry.UnrecordedMentions{}, ctx.Err()
}

// TestATextCheckThatRanOutOfTimeIsSaid: the check that finds a function passed
// as a value can stop at its time budget before it has read anything. Whether
// such a use exists is then not known, and tests answered "0 test(s)" and
// callers "0 caller(s)" as facts (audit F17).
func TestATextCheckThatRanOutOfTimeIsSaid(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, passedByName)
	fs.srv.capDeps.Registry = lateText{fs.srv.deps.Registry}

	for tool, args := range map[string]map[string]any{
		"tests":   {"symbol": "handleResponse"},
		"callers": {"name": "handleResponse"},
		"impact":  {"symbol": "handleResponse"},
		"plan":    {"symbol": "handleResponse"},
	} {
		text := mustAnswer(t, fs, tool, args)
		first := firstLine(text)
		if !strings.HasPrefix(first, leadIncomplete+" — ") || !strings.Contains(first, "stopped at its time limit") {
			t.Errorf("%s does not say its check did not finish: %q", tool, first)
		}
		if strings.Contains(first, "0 test(s)") {
			t.Errorf("%s states an absence of tests as a fact: %q", tool, first)
		}
		// Nothing was found, so nothing may say that something was.
		for _, claim := range []string{"occurs where no call is recorded", "occurs in code that is not recorded as a call", "Too many files"} {
			if strings.Contains(text, claim) {
				t.Errorf("%s says %q of a check that read nothing:\n%s", tool, claim, text)
			}
		}
		if strings.Contains(text, "Certainty high") {
			t.Errorf("%s is certain with its check unfinished:\n%s", tool, text)
		}
	}

	files := mustAnswer(t, fs, "tests", map[string]any{"files": []string{"lib/app.js"}})
	if !strings.Contains(files, "stopped at its time limit") {
		t.Errorf("tests for a file does not say its checks did not finish:\n%s", files)
	}
}
