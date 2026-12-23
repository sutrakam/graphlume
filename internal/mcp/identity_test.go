package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// lockedBuffer is an audit sink a test reads while HTTP handlers write it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) events(t *testing.T) []AuditEvent {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []AuditEvent
	for _, line := range strings.Split(strings.TrimSpace(b.buf.String()), "\n") {
		if line == "" {
			continue
		}
		var ev AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("audit line is not an event: %v\n%s", err, line)
		}
		out = append(out, ev)
	}
	return out
}

func (b *lockedBuffer) text() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func withSessionMode(m SessionMode) fullOption { return func(d *Deps) { d.SessionMode = m } }

// auditedHTTP serves a full-profile server over Streamable HTTP, stateless or
// not, with an audit log the test can read.
func auditedHTTP(t *testing.T, mode SessionMode) (*Server, string, *lockedBuffer) {
	t.Helper()
	log := &lockedBuffer{}
	fs := newFullServer(t, seedPaymentGraph, withAudit(NewAuditLog(log)), withSessionMode(mode))
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return fs.srv.SDK() },
		&sdk.StreamableHTTPOptions{Stateless: mode == SessionModeStateless})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return fs.srv, ts.URL, log
}

// headerTransport adds fixed headers to every request a client sends.
type headerTransport map[string]string

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// httpClient connects one SDK client, named name@version, sending headers.
func httpClient(t *testing.T, url, name, version string, headers map[string]string) *sdk.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	c := sdk.NewClient(&sdk.Implementation{Name: name, Version: version}, nil)
	cs, err := c.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint: url, HTTPClient: &http.Client{Transport: headerTransport(headers)}, MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatalf("connect %s: %v", name, err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// TestAuditIdentityStdioHeaderStatefulStateless walks the four rows of the
// identity scheme in identity.go.
func TestAuditIdentityStdioHeaderStatefulStateless(t *testing.T) {
	parallelTest(t)
	t.Run("stdio is one process", func(t *testing.T) {
		var buf lockedBuffer
		fs := newFullServer(t, seedPaymentGraph, withAudit(NewAuditLog(&buf)), withSessionMode(SessionModeStdio))
		callTool(t, fs.sess, "symbol", map[string]any{"name": "updateStatus"})
		callTool(t, fs.sess, "callers", map[string]any{"name": "updateStatus"})
		want := regexp.MustCompile(fmt.Sprintf(`^stdio-%d-\d+$`, os.Getpid()))
		evs := buf.events(t)
		if len(evs) != 2 {
			t.Fatalf("recorded %d events, want 2", len(evs))
		}
		for _, ev := range evs {
			if !want.MatchString(ev.Session) || ev.Session != evs[0].Session {
				t.Fatalf("stdio session = %q, want one stdio-<pid>-<start> for the process", ev.Session)
			}
		}
	})

	t.Run("header is hashed, never written", func(t *testing.T) {
		const runner = "ci-job-4711-alice"
		for _, mode := range []SessionMode{SessionModeHTTP, SessionModeStateless} {
			_, url, log := auditedHTTP(t, mode)
			cs := httpClient(t, url, "runner", "2", map[string]string{SessionHeader: runner})
			callTool(t, cs, "symbol", map[string]any{"name": "updateStatus"})
			evs := log.events(t)
			if len(evs) != 1 || !regexp.MustCompile(`^hdr-[0-9a-f]{16}$`).MatchString(evs[0].Session) {
				t.Fatalf("%s: session with %s = %+v, want hdr-<16 hex>", mode, SessionHeader, evs)
			}
			if strings.Contains(log.text(), runner) {
				t.Fatalf("%s: the audit log holds the %s value as sent:\n%s", mode, SessionHeader, log.text())
			}
		}
	})

	t.Run("stateful HTTP keeps the transport's session", func(t *testing.T) {
		_, url, log := auditedHTTP(t, SessionModeHTTP)
		cs := httpClient(t, url, "agent", "1", nil)
		callTool(t, cs, "symbol", map[string]any{"name": "updateStatus"})
		evs := log.events(t)
		if len(evs) != 1 || evs[0].Session == "" || evs[0].Session != cs.ID() {
			t.Fatalf("stateful session = %+v, want the Mcp-Session-Id %q", evs, cs.ID())
		}
		if evs[0].Client != "" {
			t.Fatalf("a stateful event names its client %q; only stateless calls are grouped by client", evs[0].Client)
		}
	})

	t.Run("stateless without a header is unknown, per client", func(t *testing.T) {
		_, url, log := auditedHTTP(t, SessionModeStateless)
		cs := httpClient(t, url, "agent", "1.2", nil)
		callTool(t, cs, "symbol", map[string]any{"name": "updateStatus"})
		evs := log.events(t)
		if len(evs) != 1 || evs[0].Session != UnknownSession || evs[0].Client != "agent@1.2" {
			t.Fatalf("stateless event = %+v, want session %q, client agent@1.2", evs, UnknownSession)
		}
	})
}

// TestAuditStatelessSessionSeparation: concurrent stateless clients are told
// apart by X-GraphLume-Session when they send it, and grouped per client,
// labelled as such, when they do not.
func TestAuditStatelessSessionSeparation(t *testing.T) {
	parallelTest(t)
	_, url, log := auditedHTTP(t, SessionModeStateless)

	clients := []*sdk.ClientSession{
		httpClient(t, url, "runner", "1", map[string]string{SessionHeader: "job-a"}),
		httpClient(t, url, "runner", "1", map[string]string{SessionHeader: "job-b"}),
		httpClient(t, url, "agent", "1", nil),
		httpClient(t, url, "agent", "1", nil),
		httpClient(t, url, "other", "3", nil),
	}
	var wg sync.WaitGroup
	for _, cs := range clients {
		wg.Add(1)
		go func(cs *sdk.ClientSession) {
			defer wg.Done()
			for i := 0; i < 3; i++ {
				if _, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
					Name: "symbol", Arguments: map[string]any{"name": "updateStatus"},
				}); err != nil {
					t.Error(err)
				}
			}
		}(cs)
	}
	wg.Wait()

	groups := map[string]int{}
	for _, ev := range log.events(t) {
		groups[AuditGroupKey(ev)]++
	}
	if len(groups) != 4 {
		t.Fatalf("groups = %v, want 4: two header sessions, agent@1 and other@3", groups)
	}
	if groups[UnknownSession+" agent@1"] != 6 || groups[UnknownSession+" other@3"] != 3 {
		t.Fatalf("per-client groups = %v, want agent@1 x6 and other@3 x3", groups)
	}

	sum, err := SummarizeAudit(strings.NewReader(log.text()), AuditSummaryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.SessionCount != 4 || sum.ClientGroups != 2 {
		t.Fatalf("summary sessions=%d client_groups=%d, want 4 and 2", sum.SessionCount, sum.ClientGroups)
	}
	// Three identical calls from each client: a loop per group that made
	// them, and none from adding two clients' calls together.
	if sum.LoopCount != 4 {
		t.Fatalf("loops = %d, want 4 (one per group; agent@1's six calls are one group)", sum.LoopCount)
	}
}

// TestStatelessNeverFabricatesSession: with no header a stateless call has no
// session, whatever else the request carries. A traceparent is kept as the
// call's trace only, an Mcp-Session-Id the client sends is ignored, and a
// client that names itself nowhere is recorded with no client.
func TestStatelessNeverFabricatesSession(t *testing.T) {
	parallelTest(t)
	_, url, log := auditedHTTP(t, SessionModeStateless)
	const trace = "4bf92f3577b34da6a3ce929d0e0e4736"

	post := func(headers map[string]string, body string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d: %s", resp.StatusCode, b)
		}
	}
	// A 2025-11-25 request on a stateless server: no initialize, so no
	// clientInfo, and a session id the server never issued.
	legacy := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"symbol","arguments":{"name":"updateStatus"}}}`
	post(map[string]string{
		"Mcp-Protocol-Version": "2025-11-25",
		"Mcp-Session-Id":       "made-up-by-the-client",
		"traceparent":          "00-" + trace + "-00f067aa0ba902b7-01",
	}, legacy)
	post(map[string]string{"Mcp-Protocol-Version": "2025-11-25", "traceparent": "00-" + trace + "-00f067aa0ba902b8-01"}, legacy)
	// Not a traceparent: kept nowhere.
	post(map[string]string{"Mcp-Protocol-Version": "2025-11-25", "traceparent": "garbage"}, legacy)

	evs := log.events(t)
	if len(evs) != 3 {
		t.Fatalf("recorded %d events, want 3", len(evs))
	}
	for i, ev := range evs {
		if ev.Session != UnknownSession {
			t.Errorf("event %d: session %q, want %q", i, ev.Session, UnknownSession)
		}
		if ev.Client != "" {
			t.Errorf("event %d: client %q for a client that sent no clientInfo", i, ev.Client)
		}
	}
	if evs[0].Trace != trace || evs[1].Trace != trace || evs[2].Trace != "" {
		t.Errorf("traces = %q, %q, %q; want the trace id twice, then none", evs[0].Trace, evs[1].Trace, evs[2].Trace)
	}
	if strings.Contains(log.text(), "made-up-by-the-client") {
		t.Error("a client-sent Mcp-Session-Id reached the audit log on a stateless server")
	}
}

func TestTraceIDAcceptsOnlyW3CTraceparent(t *testing.T) {
	parallelTest(t)
	cases := map[string]string{
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01": "4bf92f3577b34da6a3ce929d0e0e4736",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01": "",
		"ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01": "",
		"00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01": "",
		"00-4bf92f3577b34da6a3ce929d0e0e473-00f067aa0ba902b7-01":  "",
		"": "",
	}
	for in, want := range cases {
		if got := traceID(in); got != want {
			t.Errorf("traceID(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestUsageStatsLabelledPerClientInStateless: a stateless server has no
// sessions, so stats counts per client (or per X-GraphLume-Session) and
// says so, rather than presenting a client's calls as one conversation.
func TestUsageStatsLabelledPerClientInStateless(t *testing.T) {
	parallelTest(t)
	_, url, _ := auditedHTTP(t, SessionModeStateless)

	agentA := httpClient(t, url, "agent", "1", nil)
	agentB := httpClient(t, url, "agent", "1", nil) // a second conversation of one client
	other := httpClient(t, url, "other", "2", nil)
	runner := httpClient(t, url, "agent", "1", map[string]string{SessionHeader: "job-7"})

	callTool(t, agentA, "symbol", map[string]any{"name": "updateStatus"})
	callTool(t, agentB, "callers", map[string]any{"name": "updateStatus"})
	callTool(t, other, "symbol", map[string]any{"name": "updateStatus"})
	callTool(t, runner, "symbol", map[string]any{"name": "updateStatus"})
	callTool(t, runner, "symbol", map[string]any{"name": "updateStatus"})
	callTool(t, runner, "symbol", map[string]any{"name": "updateStatus"})

	st, text := sessionStatsOf(t, agentA)
	flat := oneLine(text)
	if st.Scope != "client" || st.Client != "agent@1" || st.Calls != 2 {
		t.Fatalf("agent@1 stats: scope=%q client=%q calls=%d; want client, agent@1, 2 (both conversations)",
			st.Scope, st.Client, st.Calls)
	}
	for _, want := range []string{
		"This client (agent@1) has made 2 tool call(s)",
		"Counts are per client, not per conversation",
		"scope=client client=agent@1",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("agent@1 report does not say %q:\n%s", want, text)
		}
	}
	if strings.Contains(flat, "This session") {
		t.Errorf("a stateless report speaks of a session:\n%s", text)
	}

	if st, _ := sessionStatsOf(t, other); st.Scope != "client" || st.Client != "other@2" || st.Calls != 1 {
		t.Errorf("other@2 stats: scope=%q client=%q calls=%d; want client, other@2, 1", st.Scope, st.Client, st.Calls)
	}
	st, text = sessionStatsOf(t, runner)
	if st.Scope != "client" || st.Calls != 3 || !strings.Contains(oneLine(text), "This "+SessionHeader+" group has made 3") {
		t.Errorf("header group stats: scope=%q calls=%d; want client, 3, grouped by the header:\n%s", st.Scope, st.Calls, text)
	}

	// The stateful server still reports one session.
	_, statefulURL, _ := auditedHTTP(t, SessionModeHTTP)
	cs := httpClient(t, statefulURL, "agent", "1", nil)
	callTool(t, cs, "symbol", map[string]any{"name": "updateStatus"})
	if st, _ := sessionStatsOf(t, cs); st.Scope != "session" || st.Client != "" || st.Calls != 1 {
		t.Errorf("stateful stats: scope=%q client=%q calls=%d; want session, none, 1", st.Scope, st.Client, st.Calls)
	}
}
