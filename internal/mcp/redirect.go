package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/redirect"
)

// redirectPathTextBytes bounds a path a redirect line prints. Redirect paths
// do not pass through Bound's per-item clipping, and the source is a header's
// text, so it is clipped here; without it MaxTotalBytes is not a guarantee.
const redirectPathTextBytes = 200

// maxRedirects bounds the redirects one answer carries: a lookup whose rows
// sit in many generated files is one to narrow, not to redirect file by file.
const maxRedirects = 10

// attachRedirects sets resp.Redirects for the generated files among the
// answer's rows.
//
// A failed read leaves the answer as it was and says so in a note: the rows
// are still correct, and an error here would turn a found definition into an
// isError over a fact the agent can neither see nor fix.
func (s *Server) attachRedirects(ctx context.Context, runID int64, resp *Response) {
	if s.deps.Registry == nil || len(resp.Items) == 0 {
		return
	}
	paths := make([]string, 0, len(resp.Items))
	for _, it := range resp.Items {
		paths = append(paths, it.Path)
	}
	rds, err := redirect.For(ctx, s.deps.Registry, runID, paths)
	if err != nil {
		resp.Notes = append(resp.Notes, "Whether these files are generated could not be read: "+err.Error())
		return
	}
	if len(rds) > maxRedirects {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d more generated-file redirect(s) are not shown; pass path to narrow.", len(rds)-maxRedirects))
		rds = rds[:maxRedirects]
	}
	resp.Redirects = rds
}

// renderRedirect is one redirect as the text an agent reads.
func renderRedirect(rd redirect.Redirect) string {
	var b strings.Builder
	b.WriteString("redirect: " + singleLine(clip(rd.From, redirectPathTextBytes)) + " is generated")
	if rd.Generator != "" {
		b.WriteString(" by " + singleLine(clip(rd.Generator, redirectPathTextBytes)))
	}
	fmt.Fprintf(&b, " (marker on line %d)", rd.MarkerLine)
	src := clip(rd.Source, redirectPathTextBytes)
	switch rd.Status {
	case redirect.StatusResolved:
		fmt.Fprintf(&b, "; edit its source %s instead and regenerate [confidence=%s match=%s]",
			singleLine(clip(rd.To, redirectPathTextBytes)), singleLine(string(rd.Confidence)), singleLine(string(rd.Match)))
	case redirect.StatusAmbiguous:
		shown := make([]string, len(rd.Candidates))
		for i, c := range rd.Candidates {
			shown[i] = singleLine(clip(c, redirectPathTextBytes))
		}
		fmt.Fprintf(&b, "; its header names source %q, which %d indexed files match (%s); none was chosen",
			src, rd.CandidateCount, strings.Join(shown, ", "))
	case redirect.StatusUnresolved:
		fmt.Fprintf(&b, "; its header names source %q, which no indexed file matches (it may be outside the repository or excluded from the index)",
			src)
	case redirect.StatusUnnamed:
		b.WriteString("; its header names no source")
	}
	b.WriteString("\n")
	return b.String()
}
