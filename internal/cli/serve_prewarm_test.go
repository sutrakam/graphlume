package cli

import (
	"context"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	devmcp "github.com/sutrakam/graphlume/internal/mcp"
)

// stubPrewarm replaces servePrewarm with one that records each start and then
// holds until its context ends: the slowest warm-up there can be. ended
// receives once the stub returns.
func stubPrewarm(t *testing.T) (calls *atomic.Int32, started, ended chan struct{}) {
	t.Helper()
	calls = new(atomic.Int32)
	started = make(chan struct{}, 4)
	ended = make(chan struct{}, 4)
	prev := servePrewarm
	servePrewarm = func(ctx context.Context, _ *devmcp.Server) {
		calls.Add(1)
		started <- struct{}{}
		<-ctx.Done()
		ended <- struct{}{}
	}
	t.Cleanup(func() { servePrewarm = prev })
	return calls, started, ended
}

var mcpEndpointLine = regexp.MustCompile(`MCP over HTTP: (\S+)`)

// serve starts the index warm-up once, answers the handshake and a tool call
// while it is still running, and does not return (and close the index) until
// the warm-up has ended.
func TestServeStartsThePrewarmWithoutWaitingForIt(t *testing.T) {
	calls, started, ended := stubPrewarm(t)
	root := queryFixture(t)
	t.Setenv(mcpTokenEnv, testToken)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := NewRoot()
	var out syncBuffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--project", root, "--quiet", "serve", "--http", "127.0.0.1:0"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()

	var endpoint string
	deadline := time.After(60 * time.Second)
	for endpoint == "" {
		select {
		case err := <-done:
			t.Fatalf("serve ended before it listened: %v\n%s", err, out.String())
		case <-deadline:
			t.Fatalf("serve did not listen within a minute:\n%s", out.String())
		case <-time.After(20 * time.Millisecond):
			if m := mcpEndpointLine.FindStringSubmatch(out.String()); m != nil {
				endpoint = m[1]
			}
		}
	}
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("serve never started the index warm-up")
	}

	// The warm-up still holds (it ends only with serve), and the handshake
	// and a tool call are answered anyway.
	cs := connectAt(t, endpoint, protocolStateful)
	callOverview(t, cs)
	if n := calls.Load(); n != 1 {
		t.Errorf("the warm-up started %d times, want once", n)
	}
	select {
	case <-ended:
		t.Fatal("the warm-up's context ended while serve was still running")
	default:
	}

	_ = cs.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v\n%s", err, out.String())
	}
	select {
	case <-ended:
	default:
		t.Fatal("serve returned before the warm-up ended; the index would be closed under it")
	}
}

// --list-tools prints and exits: nothing to warm.
func TestServeListToolsDoesNotWarm(t *testing.T) {
	calls, _, _ := stubPrewarm(t)
	root := queryFixture(t)
	if out, err := run(t, root, "serve", "--list-tools"); err != nil {
		t.Fatalf("serve --list-tools: %v\n%s", err, out)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("--list-tools started the warm-up %d times, want none", n)
	}
}
