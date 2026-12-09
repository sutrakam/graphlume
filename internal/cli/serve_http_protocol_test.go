package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// The two MCP protocol generations the HTTP transport serves. 2026-07-28
// removed the initialize handshake and Mcp-Session-Id (SEP-2575, SEP-2567);
// go-sdk v1.8.0 offers it only on a stateless handler.
const (
	protocolStateless = "2026-07-28"
	protocolStateful  = "2025-11-25"
)

// connectAt is connect with the protocol version the client asks for first.
func connectAt(t *testing.T, endpoint, version string) *sdk.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	client := sdk.NewClient(&sdk.Implementation{Name: "proto-test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: &http.Client{Transport: headerRT{map[string]string{"Authorization": "Bearer " + testToken}}},
		MaxRetries: -1,
	}, &sdk.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatalf("connect asking for %s: %v", version, err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func negotiated(cs *sdk.ClientSession) string {
	if r := cs.InitializeResult(); r != nil {
		return r.ProtocolVersion
	}
	return ""
}

func callOverview(t *testing.T, cs *sdk.ClientSession) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "overview", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("call overview: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("overview returned no content")
	}
}

// rawPost sends one JSON-RPC message with the headers given and returns the
// status and the Mcp-Session-Id the server set, if any.
func rawPost(t *testing.T, endpoint string, headers map[string]string, body string) (int, string, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Mcp-Session-Id"), string(b)
}

// newProtocolCall is a 2026-07-28 tools/call: no session, the protocol
// version and client capabilities in _meta.
func newProtocolCall(tool string) string {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{
			"name": tool, "arguments": map[string]any{},
			"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion":    protocolStateless,
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
				"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "raw", "version": "1"},
			},
		},
	})
	return string(b)
}

func TestServeHTTPStatelessNegotiates20260728(t *testing.T) {
	parallelTest(t)
	ts, _ := httpTestServerWith(t, httpServeOptions{Stateless: true})
	cs := connectAt(t, ts.URL+mcpPath, "")
	if got := negotiated(cs); got != protocolStateless {
		t.Fatalf("a stateless server negotiated %q with a current client, want %s", got, protocolStateless)
	}
	callOverview(t, cs)

	// No session is ever handed out, whatever the client sends.
	status, sid, body := rawPost(t, ts.URL+mcpPath, map[string]string{
		"Mcp-Protocol-Version": protocolStateless, "Mcp-Method": "tools/call", "Mcp-Name": "overview",
	}, newProtocolCall("overview"))
	if status != http.StatusOK {
		t.Fatalf("2026-07-28 tools/call: status %d, body %s", status, body)
	}
	if sid != "" {
		t.Fatalf("a stateless server set Mcp-Session-Id %q", sid)
	}
}

func TestServeHTTPStatefulStillNegotiates20251125(t *testing.T) {
	parallelTest(t)
	ts, _ := httpTestServerWith(t, httpServeOptions{})
	cs := connectAt(t, ts.URL+mcpPath, "")
	if got := negotiated(cs); got != protocolStateful {
		t.Fatalf("the default (stateful) server negotiated %q, want %s", got, protocolStateful)
	}
	if cs.ID() == "" {
		t.Fatal("the stateful server gave the client no Mcp-Session-Id")
	}
	callOverview(t, cs)

	// A request on the new protocol is refused with the versions this server
	// does accept, never half-served.
	status, _, body := rawPost(t, ts.URL+mcpPath, map[string]string{
		"Mcp-Protocol-Version": protocolStateless, "Mcp-Method": "tools/call", "Mcp-Name": "overview",
	}, newProtocolCall("overview"))
	if status != http.StatusBadRequest || !strings.Contains(body, protocolStateful) {
		t.Fatalf("2026-07-28 call to a stateful server: status %d body %s; want 400 naming %s", status, body, protocolStateful)
	}
}

// TestServeHTTPDualProtocol: one stateless server answers both generations,
// and on 2026-07-28 it holds a request to its Mcp-Method and Mcp-Name headers
// (SEP-2243). go-sdk v1.8.0 validates both for that version
// (validateMcpHeaders in streamable_headers.go), so this checks it rather
// than assumes it.
func TestServeHTTPDualProtocol(t *testing.T) {
	parallelTest(t)
	ts, _ := httpTestServerWith(t, httpServeOptions{Stateless: true})
	endpoint := ts.URL + mcpPath

	for _, version := range []string{protocolStateless, protocolStateful} {
		cs := connectAt(t, endpoint, version)
		if got := negotiated(cs); got != version {
			t.Fatalf("asked for %s, negotiated %q", version, got)
		}
		callOverview(t, cs)
	}

	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"matching headers", map[string]string{"Mcp-Method": "tools/call", "Mcp-Name": "overview"}, http.StatusOK},
		{"missing Mcp-Method", map[string]string{"Mcp-Name": "overview"}, http.StatusBadRequest},
		{"wrong Mcp-Method", map[string]string{"Mcp-Method": "tools/list", "Mcp-Name": "overview"}, http.StatusBadRequest},
		{"missing Mcp-Name", map[string]string{"Mcp-Method": "tools/call"}, http.StatusBadRequest},
		{"wrong Mcp-Name", map[string]string{"Mcp-Method": "tools/call", "Mcp-Name": "search"}, http.StatusBadRequest},
	}
	for _, c := range cases {
		h := map[string]string{"Mcp-Protocol-Version": protocolStateless}
		for k, v := range c.headers {
			h[k] = v
		}
		status, _, body := rawPost(t, endpoint, h, newProtocolCall("overview"))
		if status != c.want {
			t.Errorf("%s: status %d, want %d (body %s)", c.name, status, c.want, body)
		}
		if c.want == http.StatusBadRequest && !strings.Contains(body, "-32020") {
			t.Errorf("%s: body %s does not carry the header-mismatch code -32020", c.name, body)
		}
	}
}

// TestServeStatelessNeedsHTTP: --stateless describes the HTTP transport; on
// stdio it would be a flag that silently does nothing.
func TestServeStatelessNeedsHTTP(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	_, err := run(t, root, "serve", "--stateless")
	if err == nil || !strings.Contains(err.Error(), "--stateless applies only with --http") {
		t.Fatalf("serve --stateless without --http: err = %v", err)
	}
}

func TestServeSessionMode(t *testing.T) {
	parallelTest(t)
	for _, c := range []struct {
		addr      string
		stateless bool
		want      devmcp.SessionMode
	}{
		{"", false, devmcp.SessionModeStdio},
		{"", true, devmcp.SessionModeStdio},
		{"127.0.0.1:7788", false, devmcp.SessionModeHTTP},
		{"127.0.0.1:7788", true, devmcp.SessionModeStateless},
	} {
		if got := serveSessionMode(c.addr, c.stateless); got != c.want {
			t.Errorf("serveSessionMode(%q, %v) = %q, want %q", c.addr, c.stateless, got, c.want)
		}
	}
}
