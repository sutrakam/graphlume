package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// captureFamilyRows words what each index.capture family holds, for a note
// that says the index left it out.
var captureFamilyRows = map[string]string{
	config.CaptureFields: "field definitions (struct, class and object members)",
	config.CaptureIO:     "table reads and writes, event publications and subscriptions, and outbound HTTP calls",
}

// captureNote says when this answer reads a family of rows index.capture left
// out of the run: an empty or short answer is then what the index never
// extracted, not what the code holds. clause is the first line's part.
func (s *Server) captureNote(ctx context.Context, runID int64, reads []string) (note, clause string) {
	if len(reads) == 0 || s.deps.Registry == nil {
		return "", ""
	}
	kept, all, err := s.deps.Registry.RunCapture(ctx, runID)
	if err != nil || all {
		return "", ""
	}
	var missing []string
	for _, f := range reads {
		if !slices.Contains(kept, f) && !slices.Contains(missing, f) {
			missing = append(missing, f)
		}
	}
	if len(missing) == 0 {
		return "", ""
	}
	slices.Sort(missing)
	var what []string
	for _, f := range missing {
		what = append(what, fmt.Sprintf("%s (%s)", f, captureFamilyRows[f]))
	}
	clause = "index.capture leaves out " + strings.Join(missing, " and ")
	note = "This index was built with index.capture leaving out " + strings.Join(what, "; ") +
		", so this answer cannot list them: an empty or short result says nothing about the code. " +
		"Add the family to index.capture in .graphlume.yml to index it."
	return note, clause
}

// captureReadsOfSQL is the families a graph query reads, judged from the
// tables and kinds it names.
func captureReadsOfSQL(q string) []string {
	l := strings.ToLower(q)
	var out []string
	if strings.Contains(l, "data_access") || strings.Contains(l, "client_call") || strings.Contains(l, "event") {
		out = append(out, config.CaptureIO)
	}
	if strings.Contains(l, "'field'") {
		out = append(out, config.CaptureFields)
	}
	return out
}
