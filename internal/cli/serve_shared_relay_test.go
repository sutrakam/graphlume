package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/multirepo"
)

// lineServer is a stand-in shared server: it takes one connection, answers
// the hello, and hands the test each line the relay sends.
type lineServer struct {
	conn  net.Conn
	lines chan string
}

func startLineServer(t *testing.T, sock string) chan *lineServer {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan *lineServer, 1)
	go func() {
		conn, err := ln.Accept()
		_ = ln.Close() // and its socket: the next dial finds no server
		if err != nil {
			return
		}
		br := bufio.NewReader(conn)
		_, _ = br.ReadString('\n')
		_, _ = conn.Write([]byte(`{"ok":true}` + "\n"))
		s := &lineServer{conn: conn, lines: make(chan string, 16)}
		out <- s
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				close(s.lines)
				return
			}
			s.lines <- strings.TrimSpace(line)
		}
	}()
	return out
}

func waitFor[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(20 * time.Second):
		t.Fatalf("no %s within 20 s", what)
		panic("unreachable")
	}
}

// TestRelayOutlivesItsServer: a shared server that died took every client's
// GraphLume with it, without a word. The relay now answers what the dead
// server left unanswered, and opens the client's session again on a new
// server when the client next asks.
func TestRelayOutlivesItsServer(t *testing.T) {
	sock := sharedSocketForTest(t)
	first := startLineServer(t, sock)
	started := make(chan chan *lineServer, 4)
	prev := startSharedDaemon
	startSharedDaemon = func(path string, _ sharedFlags) error {
		started <- startLineServer(t, path)
		return nil
	}
	t.Cleanup(func() { startSharedDaemon = prev })

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- relayShared(context.Background(), sock, t.TempDir(), sharedTestFlags, inR, outW, nil)
		_ = outW.Close()
	}()
	fromRelay := make(chan string, 16)
	go func() {
		br := bufio.NewReader(outR)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			fromRelay <- strings.TrimSpace(line)
		}
	}()
	send := func(line string) { _, _ = inW.Write([]byte(line + "\n")) }

	const (
		initialize  = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
		initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	)
	s1 := waitFor(t, "first server", first)
	send(initialize)
	waitFor(t, "initialize", s1.lines)
	_, _ = s1.conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"first":true}}` + "\n"))
	if got := waitFor(t, "answer", fromRelay); !strings.Contains(got, `"first":true`) {
		t.Fatalf("the client got %s", got)
	}
	send(initialized)
	waitFor(t, "initialized", s1.lines)
	send(`{"jsonrpc":"2.0","id":"cancelled","method":"tools/call"}`)
	waitFor(t, "call", s1.lines)
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"cancelled"}}`)
	waitFor(t, "cancellation", s1.lines)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call"}`)
	waitFor(t, "call", s1.lines)

	_ = s1.conn.Close()
	var reply struct {
		ID    int
		Error struct{ Message string }
	}
	if got := waitFor(t, "answer for the lost request", fromRelay); json.Unmarshal([]byte(got), &reply) != nil ||
		reply.ID != 2 || !strings.Contains(reply.Error.Message, "stopped before it answered") {
		t.Fatalf("the request the server took with it was answered %s", got)
	}
	select {
	case <-started:
		t.Fatal("an idle relay started a server the user may have stopped on purpose")
	case err := <-done:
		t.Fatalf("the relay ended with its server: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call"}`)
	s2 := waitFor(t, "second server's connection", waitFor(t, "second server", started))
	got := []string{waitFor(t, "replayed initialize", s2.lines)}
	_, _ = s2.conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"second":true}}` + "\n"))
	got = append(got, waitFor(t, "replayed initialized", s2.lines), waitFor(t, "request", s2.lines))
	if want := []string{initialize, initialized, `{"jsonrpc":"2.0","id":3,"method":"tools/call"}`}; !slices.Equal(got, want) {
		t.Fatalf("the new server got %q, want %q", got, want)
	}
	_, _ = s2.conn.Write([]byte(`{"jsonrpc":"2.0","id":3,"result":{}}` + "\n"))
	if got := waitFor(t, "answer", fromRelay); got != `{"jsonrpc":"2.0","id":3,"result":{}}` {
		t.Fatalf("the client got %s; the second answer to its initialize must not reach it", got)
	}

	_ = inW.Close()
	if _, open := <-s2.lines; open {
		t.Error("the server got a line after the client closed")
	}
	_ = s2.conn.Close()
	if err := waitFor(t, "end of the relay", done); err != nil {
		t.Errorf("relay: %v", err)
	}
}

// TestRelaySaysWhyNoServerCouldBeUsed: when no new server can be reached the
// request is answered with the reason, and the relay tries again at the next.
func TestRelaySaysWhyNoServerCouldBeUsed(t *testing.T) {
	a, _ := twoProjects(t)
	sock := sharedSocketForTest(t)
	g := globalFor(t, a, "")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	ln, err := listenShared(sock)
	if err != nil {
		t.Fatal(err)
	}
	s := newSharedServer(ctx, g, sharedTestOpts, multirepo.RuntimePoolConfig{}, 0)
	served := make(chan struct{})
	go func() { defer close(served); _ = s.Serve(ln) }()

	fail := true
	prevStart, prevWait := startSharedDaemon, sharedStartWait
	sharedStartWait = 10 * time.Second
	startSharedDaemon = func(path string, _ sharedFlags) error {
		if fail {
			return os.ErrPermission
		}
		startSharedForTest(t, g, path)
		return nil
	}
	t.Cleanup(func() { startSharedDaemon, sharedStartWait = prevStart, prevWait })

	cs := relayClient(t, sock, a)
	_ = overviewText(t, cs)
	stop()
	<-served
	s.Close()
	_, err = cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "overview", Arguments: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "permission denied") && !strings.Contains(err.Error(), "stopped before it answered") {
		t.Fatalf("a call with no server to answer it: %v", err)
	}
	fail = false
	if text := overviewText(t, cs); !strings.Contains(text, "alphaproj") {
		t.Fatalf("the same client once a server starts got:\n%s", text)
	}
}
