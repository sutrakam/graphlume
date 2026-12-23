package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- one surface
//
// EVERY PROTOCOL REACHES THE SAME TOOLS THROUGH THE SAME CODE.
//
// An agent may speak MCP over stdio, MCP over HTTP, plain HTTP with JSON
// function calls, or nothing but a shell. A tool that exists for one of those
// and not the others is a tool most agents cannot use — and a tool implemented
// once per protocol is three implementations that drift: one bounds its
// output, one forgets the coverage caveat, one validates differently.
//
// So the REST endpoint and `graphlume tool` do not call handlers. They open an
// in-process MCP client against this server and call tools/list and
// tools/call exactly as a remote agent would. Whatever a handler does — schema
// validation, bounding, untrusted-content framing, the audit
// record — the other front ends get by construction, and a parity test only
// has to compare text.
//
// The one difference is state. A protocol session is a conversation, so the
// server remembers what it already sent and elides repeats (dedup.go). A REST
// call and a CLI invocation are single questions from callers that share no
// memory; eliding a repeat there would point at an answer the caller never
// saw. Front-end sessions are therefore registered as stateless.

// ToolInfo describes one exposed tool to a non-MCP front end.
type ToolInfo struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description"`
	// InputSchema is the JSON Schema the SDK derived from the argument type.
	InputSchema json.RawMessage `json:"input_schema"`
	// SchemaBytes is the size of the name, description and input schema: the
	// three things a client places in a model's context for every tool it
	// exposes, on every request. EstimatedTokens is that divided by four, the
	// same estimate context labels its own budget with.
	SchemaBytes     int `json:"schema_bytes"`
	EstimatedTokens int `json:"estimated_tokens"`
	// WireBytes is the whole tool definition as tools/list sends it, which
	// also carries the output schema. A client that forwards the output
	// schema to its model pays this instead of SchemaBytes; most do not.
	WireBytes int `json:"wire_bytes"`
}

// CallResult is a tool's answer as a non-MCP front end returns it.
type CallResult struct {
	// Text is the rendered answer an agent reads.
	Text string `json:"text"`
	// Structured is the same answer as data (the Response envelope).
	Structured json.RawMessage `json:"structured,omitempty"`
	// IsError is the tool's own isError flag; see the isError policy in
	// server.go for the two things it is reserved for.
	IsError bool `json:"is_error"`
}

// ErrUnknownTool reports a name that is not a tool this profile exposes.
var ErrUnknownTool = errors.New("unknown tool")

// Invoker calls this server's tools from inside the process.
type Invoker struct {
	client *sdk.ClientSession
	server *sdk.ServerSession
	srv    *Server
}

// frontEndInfo describes an in-process session: which front end opened it and, on
// a shared server, the name of the token it answers for.
type frontEndInfo struct {
	name      string
	tokenName string
}

// NewInvoker connects an in-process client. frontEnd names the caller for the
// audit log ("rest", "cli"). Close it when done.
func (s *Server) NewInvoker(ctx context.Context, frontEnd string) (*Invoker, error) {
	return s.NewInvokerAs(ctx, frontEnd, "")
}

// NewInvokerAs is NewInvoker for one named token of a shared server: every
// call made through the returned Invoker is recorded in the audit log under
// tokenName. The name is fixed here, by the process, and nothing a caller
// sends can change it.
func (s *Server) NewInvokerAs(ctx context.Context, frontEndName, tokenName string) (*Invoker, error) {
	fe := frontEndInfo{name: frontEndName, tokenName: tokenName}
	return s.connectInvoker(ctx, &sdk.Implementation{Name: "graphlume-" + frontEndName, Version: Version}, &fe)
}

// NewConversationInvoker connects an in-process client that stands for ONE
// protocol conversation, which another server of this process is holding with
// the real client and forwards here: `serve` started before the project had an
// index, once one exists (cli/serve_noindex.go).
//
// Unlike a front end's, its session is a conversation. The server remembers
// what it sent and does not send it twice (dedup.go), and the audit log and
// the usage counters name the call as they name a protocol client's: transport
// "mcp", and on stdio the process's session. client is the real client's name
// and version when the caller knows them.
//
// One Invoker is one conversation: a caller that holds several must open one
// for each, or one conversation is pointed at source only another was sent.
func (s *Server) NewConversationInvoker(ctx context.Context, client *sdk.Implementation) (*Invoker, error) {
	if client == nil || client.Name == "" {
		client = &sdk.Implementation{Name: "graphlume-conversation", Version: Version}
	}
	return s.connectInvoker(ctx, client, nil)
}

// connectInvoker opens the in-process session; fe, when set, registers it as
// a front end's.
func (s *Server) connectInvoker(ctx context.Context, impl *sdk.Implementation, fe *frontEndInfo) (*Invoker, error) {
	clientT, serverT := sdk.NewInMemoryTransports()

	ss, err := s.sdk.Connect(ctx, serverT, nil)
	if err != nil {
		return nil, fmt.Errorf("mcp: connect in-process server: %w", err)
	}
	// Registered before the client can send anything, so the first call is
	// already stateless and already attributed.
	if fe != nil {
		s.frontEnds.Store(ss, *fe)
	}

	client := sdk.NewClient(impl, nil)
	cs, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		s.frontEnds.Delete(ss)
		_ = ss.Close()
		return nil, fmt.Errorf("mcp: connect in-process client: %w", err)
	}
	return &Invoker{client: cs, server: ss, srv: s}, nil
}

// Close ends the in-process session.
func (i *Invoker) Close() error {
	if i == nil {
		return nil
	}
	i.srv.frontEnds.Delete(i.server)
	i.srv.usage.forget(i.server)
	return i.client.Close()
}

// Tools lists the tools the active profile exposes, sorted by name.
func (i *Invoker) Tools(ctx context.Context) ([]ToolInfo, error) {
	var out []ToolInfo
	for t, err := range i.client.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("mcp: list tools: %w", err)
		}
		schema, err := json.Marshal(t.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("mcp: encode schema for %s: %w", t.Name, err)
		}
		wire, err := json.Marshal(t)
		if err != nil {
			return nil, fmt.Errorf("mcp: encode tool %s: %w", t.Name, err)
		}
		cost := len(t.Name) + len(t.Description) + len(schema)
		out = append(out, ToolInfo{
			Name:            t.Name,
			Title:           t.Title,
			Description:     t.Description,
			InputSchema:     schema,
			SchemaBytes:     cost,
			EstimatedTokens: int(EstimateTokens(int64(cost))),
			WireBytes:       len(wire),
		})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, nil
}

// Call runs one tool. args is a JSON object, or empty for a tool that takes
// none. An unknown name returns ErrUnknownTool.
func (i *Invoker) Call(ctx context.Context, name string, args json.RawMessage) (CallResult, error) {
	canonical := name
	if !i.srv.hasTool(canonical) {
		i.srv.recordUnknownTool(i.server, name, args)
		return CallResult{}, fmt.Errorf("%w %q", ErrUnknownTool, name)
	}

	return i.srv.callDirect(ctx, i.server, canonical, args)
}

// callDirect runs a tool through the server's full receiving chain, usage and
// audit middleware and per-call deadline included, as session ss, without a
// transport: the arguments are handed over as bytes and the answer comes back
// as the result the handler built.
func (s *Server) callDirect(ctx context.Context, ss *sdk.ServerSession, name string, args json.RawMessage) (CallResult, error) {
	if len(args) > 0 {
		var obj map[string]any
		if err := json.Unmarshal(args, &obj); err != nil {
			return CallResult{}, fmt.Errorf("arguments must be a JSON object: %w", err)
		}
	} else {
		args = json.RawMessage(`{}`)
	}
	req := &sdk.CallToolRequest{Session: ss, Params: &sdk.CallToolParamsRaw{Name: name, Arguments: args}}
	res, err := s.chain(ctx, methodCallTool, req)
	if err != nil {
		return CallResult{}, fmt.Errorf("mcp: call %s: %w", name, err)
	}
	tr, ok := res.(*sdk.CallToolResult)
	if !ok || tr == nil {
		return CallResult{}, fmt.Errorf("mcp: call %s: no result", name)
	}

	out := CallResult{IsError: tr.IsError}
	for _, c := range tr.Content {
		if t, ok := c.(*sdk.TextContent); ok {
			if out.Text != "" {
				out.Text += "\n"
			}
			out.Text += t.Text
		}
	}
	switch sc := tr.StructuredContent.(type) {
	case nil:
	case json.RawMessage:
		out.Structured = sc
	default:
		if raw, err := json.Marshal(sc); err == nil {
			out.Structured = raw
		}
	}
	return out, nil
}

// ToolError is a tool's own error result (isError), returned by CallDirect.
type ToolError struct {
	Tool string
	Text string
}

func (e *ToolError) Error() string { return "mcp: " + e.Tool + " failed: " + toolErrorLine(e.Text) }

func toolErrorLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// CallDirect runs one tool for an in-process caller through the same
// middleware as a protocol call (usage counters, audit log, per-call
// deadline), with no transport between: the arguments are encoded once and
// the answer is decoded once. It returns the answer, its JSON as the handler
// rendered it, and an error when the tool is unknown (ErrUnknownTool) or
// answered with an error result (*ToolError). Calls are attributed to the
// front end "direct"; a caller that needs another name or a token opens an
// Invoker, whose Call takes the same path.
func (s *Server) CallDirect(ctx context.Context, name string, args map[string]any) (*Response, []byte, error) {
	s.directOnce.Do(func() { s.directInv, s.directErr = s.NewInvoker(context.Background(), "direct") })
	if s.directErr != nil {
		return nil, nil, s.directErr
	}
	var raw json.RawMessage
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return nil, nil, fmt.Errorf("mcp: encode arguments: %w", err)
		}
		raw = b
	}
	res, err := s.directInv.Call(ctx, name, raw)
	if err != nil {
		return nil, nil, err
	}
	if res.IsError {
		return nil, nil, &ToolError{Tool: name, Text: res.Text}
	}
	var resp Response
	if len(res.Structured) > 0 {
		if err := json.Unmarshal(res.Structured, &resp); err != nil {
			return nil, nil, fmt.Errorf("mcp: decode %s answer: %w", name, err)
		}
	}
	return &resp, res.Structured, nil
}

// hasTool reports whether the active profile registered name.
func (s *Server) hasTool(name string) bool {
	for _, t := range s.tools {
		if t == name {
			return true
		}
	}
	return false
}
