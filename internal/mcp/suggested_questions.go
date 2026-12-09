package mcp

import (
	stdctx "context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/questions"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// suggestedQuestions answers context called with no task: where a newcomer
// could start asking. Each question names the index signal behind it, so it
// is a lead to follow, not a finding.
func (s *Server) suggestedQuestions(ctx stdctx.Context, call *sdk.CallToolRequest) (*sdk.CallToolResult, *Response, error) {
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, call, err)
	}
	sig, notes := questions.Gather(ctx, s.deps.Registry, runID)
	return s.reply(ctx, call, suggestionsResponse(runID, status, sig, notes))
}

// suggestionsResponse frames the suggested questions. failures are Gather's
// notes, each a signal that could not be read: with any, an empty list is not
// evidence that the index holds nothing to ask about, so the answer makes no
// absence claim and is marked incomplete.
func suggestionsResponse(runID int64, status string, sig questions.Signals, failures []string) *Response {
	qs := questions.Compose(sig, questions.MaxQuestions)
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       fmt.Sprintf("%d suggested question(s) to start from.", len(qs)),
		Notes: append([]string{
			"No task was given, so these questions come from the index itself: names its references could " +
				"not settle, files much of the code goes through, definitions nothing connects to, and " +
				"communities that refer outward more than inward. Each is a place to look, not a finding; " +
				"pass a task to get a context pack."}, failures...),
	}
	for _, q := range qs {
		resp.Items = append(resp.Items, Item{
			Kind: "suggested_question", Name: q.Question, Path: q.Path,
			Why: string(q.Kind) + ": " + q.Evidence,
		})
	}
	if len(failures) > 0 {
		resp.Reliability = &Reliability{Level: ReliabilityIncomplete,
			Lead:    "some of the index's signals could not be read, so questions may be missing",
			Reasons: failures}
		return resp
	}
	if len(qs) == 0 {
		resp.Notes = append(resp.Notes, "The index holds no ambiguous references, central files, isolated definitions or loosely held communities to ask about.")
	}
	return resp
}
