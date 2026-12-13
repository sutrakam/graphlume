package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/questions"
	"github.com/sutrakam/graphlume/pkg/model"
)

// context with no task is the entry point for someone new to the repository:
// it suggests where to start asking, from the index's own weak and central spots.
func TestContextWithoutTaskSuggestsQuestions(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedGroups(2, 3, model.ConfidenceHigh))
	res := callTool(t, fs.sess, "context", map[string]any{})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("context without a task failed:\n%s", text)
	}
	r := structured(t, res.StructuredContent)
	if len(r.Items) == 0 || len(r.Items) > questions.MaxQuestions {
		t.Fatalf("got %d suggested questions, want 1 to %d:\n%s", len(r.Items), questions.MaxQuestions, text)
	}
	for _, it := range r.Items {
		if it.Kind != "suggested_question" || it.Name == "" || it.Why == "" {
			t.Errorf("malformed suggestion: %+v", it)
		}
	}
	if !strings.Contains(text, "No task was given") {
		t.Errorf("the answer does not say why it suggests questions:\n%s", text)
	}
	// A whitespace task is the same as none.
	if res := callTool(t, fs.sess, "context", map[string]any{"task": "  "}); res.IsError {
		t.Errorf("whitespace task failed:\n%s", resultText(res))
	}
}

// A signal that could not be read is not an absence: the answer must not say
// the index holds nothing to ask about, and it is marked incomplete.
func TestSuggestedQuestionsReadFailureIsNotAbsence(t *testing.T) {
	parallelTest(t)
	resp := suggestionsResponse(7, "ready", questions.Signals{}, []string{"isolated symbols could not be read: boom"})
	all := strings.Join(resp.Notes, "\n")
	if strings.Contains(all, "The index holds no") {
		t.Errorf("an absence claim after a failed read:\n%s", all)
	}
	if resp.Reliability == nil || resp.Reliability.Level != ReliabilityIncomplete {
		t.Errorf("a failed read is not marked incomplete: %+v", resp.Reliability)
	}
	ok := suggestionsResponse(7, "ready", questions.Signals{}, nil)
	if !strings.Contains(strings.Join(ok.Notes, "\n"), "The index holds no") || ok.Reliability != nil {
		t.Errorf("a clean empty read lost its absence note or gained a reliability mark: %+v", ok)
	}
}
