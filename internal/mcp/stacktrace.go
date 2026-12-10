package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/tracelookup"
	"github.com/satyendrakumarsingh/graphlume/internal/stacktrace"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type stacktraceArgs struct {
	Trace string `json:"trace" jsonschema:"The stack trace as the runtime printed it: a Go panic or goroutine dump, a Java or Kotlin exception (Caused by and ... N more included), a Python traceback or a V8 (Node.js, Chrome) stack. At most 256 KB; paste from the first exception line."`

	// ranked (the front door's traceback) ranks the owned frames as
	// suspects by recent change and test coverage.
	ranked bool
}

func (s *Server) registerStackTrace(allowed map[string]bool) {
	addTool(s, allowed, &sdk.Tool{
		Name:        "stacktrace",
		Description: toolDescriptions()["stacktrace"],
	}, s.runStackTrace)
}

func (s *Server) runStackTrace(ctx context.Context, req *sdk.CallToolRequest, args stacktraceArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Trace) == "" {
		return failWith("invalid_argument", "Pass the stack trace as the runtime printed it.", "trace must not be empty")
	}
	tr, err := stacktrace.Parse(args.Trace)
	if errors.Is(err, stacktrace.ErrTooLarge) {
		return failWith("invalid_argument",
			"Pass the trace from its first exception line, without the rest of the log.",
			"the trace is %d bytes; at most %d are read", len(args.Trace), stacktrace.MaxInputBytes)
	}
	if err != nil {
		return failFrom(err, "parse the stack trace: %v", err)
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	rep, err := tracelookup.Resolve(ctx, s.deps.Registry, s.capDeps, runID, tr, tracelookup.Options{})
	if err != nil {
		return failFrom(err, "resolve the stack trace: %v", err)
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       stackTraceSummary(rep),
		Notes:         rep.Notes,
		StackTrace:    &rep,
	}
	if rep.Primary != nil {
		resp.Items = append(resp.Items, stackFrameItem(*rep.Primary, "suspect"))
	}
	for _, sec := range rep.Sections {
		for _, f := range sec.Frames {
			if rep.Primary != nil && f.Section == rep.Primary.Section && f.Position == rep.Primary.Position {
				continue
			}
			resp.Items = append(resp.Items, stackFrameItem(f, string(f.Status)+"_frame"))
		}
	}
	if args.ranked {
		s.rankSuspects(ctx, runID, resp, rep)
	}
	return s.reply(ctx, req, resp)
}

func stackTraceSummary(rep tracelookup.Report) string {
	if rep.Frames == 0 {
		return "No stack frame was recognised in the trace."
	}
	counts := fmt.Sprintf("%d frame(s) in %d section(s): %d owned by this repository, %d ambiguous, %d external, %d unmatched.",
		rep.Frames, len(rep.Sections), rep.Owned, rep.Ambiguous, rep.External, rep.Unmatched)
	p := rep.Primary
	if p == nil {
		return counts + " No frame is tied to one indexed file, so there is no primary suspect."
	}
	where := fmt.Sprintf("%s:%d", p.Path, p.Line)
	name := p.Symbol
	if name == "" {
		name = "top-level code"
	}
	return fmt.Sprintf("Primary suspect: %s at %s (%s). %s", name, where, p.Confidence, counts)
}

func stackFrameItem(f tracelookup.Frame, kind string) Item {
	it := Item{
		Kind:       kind,
		Name:       f.Symbol,
		FQN:        f.FQN,
		Path:       f.Path,
		Line:       f.Line,
		Confidence: string(f.Confidence),
		Excerpt:    f.Signature,
	}
	if it.Name == "" {
		it.Name = f.Function
	}
	if it.Path == "" {
		it.Path = f.File
	}
	var why strings.Builder
	fmt.Fprintf(&why, "section %d frame %d", f.Section, f.Position)
	if f.Function != "" {
		fmt.Fprintf(&why, ", %s", f.Function)
	}
	why.WriteString(": " + f.Why)
	if len(f.Candidates) > 0 {
		fmt.Fprintf(&why, "; candidates %s", strings.Join(f.Candidates, ", "))
		if f.CandidateCount > len(f.Candidates) {
			fmt.Fprintf(&why, " and %d more", f.CandidateCount-len(f.Candidates))
		}
	}
	if len(f.Tests) > 0 {
		names := make([]string, 0, len(f.Tests))
		for _, t := range f.Tests {
			names = append(names, fmt.Sprintf("%s (%s, %s)", t.Name, t.Path, t.Signal))
		}
		fmt.Fprintf(&why, "; tests: %s", strings.Join(names, ", "))
	} else if f.TestsNote != "" {
		fmt.Fprintf(&why, "; tests %s", f.TestsNote)
	}
	it.Why = why.String()
	return it
}
