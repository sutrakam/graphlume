package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Serving several repositories from one process.
//
// `serve --http --all` answers for every repository in the registry, each
// with a tool server of its own. Every tool of those servers takes the
// optional `project` argument (the server is built with Deps.Roots, which
// adds it to each schema), and RouteRepos installs the router that reads it:
// a call naming another served repository is answered by that repository's
// tools, so an agent connected to one can ask another without a second
// connection. The router sits in the receiving chain, so protocol sessions,
// the REST API and every other in-process caller are routed alike.

// RepoRouter is what RouteRepos needs from the layer that serves the
// repositories.
type RepoRouter struct {
	// Self is the id of the repository this server answers for. A call that
	// names it, or names no project, is answered here.
	Self string
	// Visible lists the ids the caller may ask for, sorted. A project
	// outside it is answered as one that does not exist, so a caller learns
	// nothing about repositories it may not see.
	Visible func(ctx context.Context) []string
	// Call answers one tool call with repository id's tools. args no longer
	// carry `project`.
	Call func(ctx context.Context, id, tool string, args json.RawMessage) (CallResult, error)
}

// RouteRepos installs r in front of this server's tools. Call it before the
// server serves.
func (s *Server) RouteRepos(r RepoRouter) {
	s.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if method != "tools/call" {
				return next(ctx, method, req)
			}
			call, ok := req.(*sdk.CallToolRequest)
			if !ok || call.Params == nil {
				return next(ctx, method, req)
			}
			want := projectOf(call.Params.Arguments)
			if want == "" || want == r.Self {
				return next(ctx, method, req)
			}
			visible := r.Visible(ctx)
			if !slices.Contains(visible, want) {
				res, _, err := s.guide(ctx, call, 0, "unknown_project",
					fmt.Sprintf("No served repository is named %s.", want),
					"Served repositories: "+strings.Join(visible, ", "),
					"Pass one of them as project, or omit project to ask "+r.Self+".")
				return res, err
			}
			start := s.now()
			out, err := r.Call(ctx, want, call.Params.Name, withoutProject(call.Params.Arguments))
			if err != nil {
				res, _, ferr := failFrom(err, "repository %s could not answer %s: %v", want, call.Params.Name, err)
				s.recordRouted(call, want, start, res)
				return res, ferr
			}
			res := routedResult(out)
			s.recordRouted(call, want, start, res)
			return res, nil
		}
	})
}

// recordRouted writes the audit line of a call this server passed to the
// served repository to. The middleware that records calls sits inside the
// router and never sees a routed one; the repository that answered records
// it as an in-process call, without the session, token or network facts that
// only this server has.
func (s *Server) recordRouted(call *sdk.CallToolRequest, to string, start time.Time, res *sdk.CallToolResult) {
	log := s.deps.Audit
	if log == nil {
		return
	}
	m := callMeasure{tool: call.Params.Name, outcome: outcomeOK, elapsed: s.now().Sub(start), started: start}
	if res != nil {
		if res.IsError {
			m.outcome = outcomeToolError
		}
		for _, c := range res.Content {
			if t, ok := c.(*sdk.TextContent); ok {
				m.resultBytes += int64(len(t.Text))
			}
		}
		m.structuredBytes = structuredSize(res.StructuredContent)
	}
	ev := s.auditEvent(call, m, nil)
	ev.RoutedTo = to
	log.Record(ev)
}

// routedResult carries another served repository's answer through
// unchanged: that repository's server already framed and bounded it.
func routedResult(out CallResult) *sdk.CallToolResult {
	res := &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: out.Text}}, IsError: out.IsError}
	if len(out.Structured) > 0 {
		res.StructuredContent = out.Structured
	}
	return res
}

// projectOf is a call's `project` argument, trimmed; empty when there is none.
func projectOf(args json.RawMessage) string {
	if len(args) == 0 {
		return ""
	}
	var a struct {
		Project string `json:"project"`
	}
	if json.Unmarshal(args, &a) != nil {
		return ""
	}
	return strings.TrimSpace(a.Project)
}

// withoutProject drops `project` from a call's arguments, for a server that
// answers the call itself.
func withoutProject(args json.RawMessage) json.RawMessage {
	return withoutArg(args, projectArg)
}

// withoutArg drops the argument name from a call's arguments.
func withoutArg(args json.RawMessage, name string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil || m == nil {
		return args
	}
	if _, has := m[name]; !has {
		return args
	}
	delete(m, name)
	out, err := json.Marshal(m)
	if err != nil {
		return args
	}
	return out
}
