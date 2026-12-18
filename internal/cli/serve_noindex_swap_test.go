package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	devmcp "github.com/sutrakam/graphlume/internal/mcp"
)

// swapSession is one protocol conversation with a stdio `serve`, and the
// audit lines it left.
type swapSession struct {
	t     *testing.T
	sess  *sdk.ClientSession
	audit string
	// id is the session id the server had when the client connected.
	id string
}

func (s *swapSession) call(tool string, args map[string]any) string {
	s.t.Helper()
	res, err := s.sess.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		s.t.Fatalf("%s: %v", tool, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// events are the audit lines of calls to tool, oldest first, once there are
// n of them: the log is written by a goroutine of its own.
func (s *swapSession) events(tool string, n int) []devmcp.AuditEvent {
	s.t.Helper()
	read := func() []devmcp.AuditEvent {
		f, err := os.Open(s.audit)
		if err != nil {
			return nil
		}
		defer f.Close()
		var out []devmcp.AuditEvent
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var ev devmcp.AuditEvent
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Tool == tool {
				out = append(out, ev)
			}
		}
		return out
	}
	var out []devmcp.AuditEvent
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if out = read(); len(out) >= n {
			break
		}
	}
	return out
}

// serveStdio starts what `graphlume serve` starts on stdio for root (the
// placeholder server when there is no index) and connects one client to it.
func serveStdio(t *testing.T, root string) *swapSession {
	t.Helper()
	g := testGlobal(t, root)
	ctx, cancel := context.WithCancel(context.Background())
	audit := filepath.Join(t.TempDir(), "audit.jsonl")
	opts := agentServerOptions{Profile: "full", SessionMode: devmcp.SessionModeStdio, AuditPath: audit}
	open := openAgentServer
	if _, err := os.Stat(g.DBPath()); err != nil {
		open = openPendingAgentServer
	}
	srv, stop, err := open(ctx, g, opts)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Run(ctx, serverT) }()
	client := sdk.NewClient(&sdk.Implementation{Name: "test-agent", Version: "1.2.3"}, nil)
	sess, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		cancel()
		stop()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close(); cancel(); <-done; stop() })
	return &swapSession{t: t, sess: sess, audit: audit, id: srv.StdioSession()}
}

func swapRepo(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	var b strings.Builder
	b.WriteString("package main\n\nfunc main() { Settle() }\n\n// Settle adds things up.\nfunc Settle() int {\n\ttotal := 0\n")
	for i := range 30 {
		fmt.Fprintf(&b, "\ttotal += %d // settle padding line %d, long enough that sending it twice is worth a pointer\n", i, i)
	}
	b.WriteString("\treturn total\n}\n")
	writeFiles(t, root, map[string]string{"main.go": b.String(), "go.mod": "module example.com/swap\n\ngo 1.22\n"})
	return root
}

func buildIndex(t *testing.T, root string) {
	t.Helper()
	for _, step := range []string{"init", "index", "resolve"} {
		if out, err := run(t, root, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
}

// TOK F3: a server that started with no index and now answers from one is the
// same conversation. Source it has sent is not sent twice, and the audit log
// names the session of the calls after the index appeared as it named the one
// before, and as a server started on an index names its own.
func TestServeKeepsTheConversationWhenTheIndexAppears(t *testing.T) {
	parallelTest(t)
	const pointer = "source withheld"
	ask := map[string]any{"name": "Settle"}

	// What a server that had its index from the start does.
	indexed := swapRepo(t)
	buildIndex(t, indexed)
	base := serveStdio(t, indexed)
	if first := base.call("definition", ask); !strings.Contains(first, "settle padding line 7") || strings.Contains(first, pointer) {
		t.Fatalf("the fixture's first answer does not carry the source:\n%s", first)
	}
	if second := base.call("definition", ask); !strings.Contains(second, pointer) {
		t.Fatalf("the fixture does not dedup, so it tests nothing:\n%s", second)
	}
	want := base.events("definition", 2)
	if len(want) != 2 || want[0].Session != base.id || want[1].Session != base.id || want[0].Transport != "mcp" {
		t.Fatalf("the fixture's audit lines: %+v", want)
	}

	// The same, on a server started before the index existed.
	root := swapRepo(t)
	s := serveStdio(t, root)
	if got := s.call("definition", ask); !strings.Contains(got, "no index yet") {
		t.Fatalf("before the index: %s", got)
	}
	buildIndex(t, root)
	if first := s.call("definition", ask); !strings.Contains(first, "settle padding line 7") || strings.Contains(first, pointer) {
		t.Fatalf("the first answer from the index does not carry the source:\n%s", first)
	}
	if second := s.call("definition", ask); !strings.Contains(second, pointer) || strings.Contains(second, "settle padding line 7") {
		t.Errorf("the source was sent twice to one conversation after the index appeared:\n%s", second)
	}
	// The call before the index is not in the log: the placeholder keeps none,
	// because a log's default place is inside a project nobody has set up.
	evs := s.events("definition", 2)
	if len(evs) != 2 {
		t.Fatalf("want the 2 calls answered from the index in the audit log, got %d: %+v", len(evs), evs)
	}
	for i, ev := range evs {
		if ev.Transport != want[0].Transport {
			t.Errorf("call %d: transport %q, want %q as on a server started with an index", i+1, ev.Transport, want[0].Transport)
		}
		if ev.Client != want[0].Client {
			t.Errorf("call %d: client %q, want %q", i+1, ev.Client, want[0].Client)
		}
		if !strings.HasPrefix(ev.Session, "stdio-") || ev.Session != s.id {
			t.Errorf("call %d: session %q, want the one the conversation began with (%q)", i+1, ev.Session, s.id)
		}
	}
}
