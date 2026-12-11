package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// sharedSocketForTest is a socket path short enough for every OS's limit on
// a Unix socket's name (104 bytes on macOS), which a test's own temporary
// directory can exceed.
func sharedSocketForTest(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "gls")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "run", "serve.sock")
}

// startSharedForTest runs a shared server for g on sock until the test ends.
func startSharedForTest(t *testing.T, g *Global, sock string) *sharedServer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := listenShared(sock)
	if err != nil {
		t.Fatal(err)
	}
	s := newSharedServer(ctx, g, agentServerOptions{Profile: config.MCPFull}, multirepo.RuntimePoolConfig{}, 0)
	done := make(chan struct{})
	go func() { defer close(done); _ = s.Serve(ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the shared server did not stop")
		}
		s.Close()
	})
	return s
}

// relayClient runs the stdio relay for root in-process, as `serve --shared`
// does for a client, and connects an MCP client to its stdin and stdout.
func relayClient(t *testing.T, sock, root string) *sdk.ClientSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	relayDone := make(chan error, 1)
	go func() {
		err := relayShared(context.Background(), sock, root, inR, outW)
		_ = outW.Close()
		relayDone <- err
	}()
	client := sdk.NewClient(&sdk.Implementation{Name: "relay-test", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cs, err := client.Connect(ctx, &sdk.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		select {
		case rerr := <-relayDone:
			t.Fatalf("connect through the relay: %v (relay: %v)", err, rerr)
		default:
		}
		t.Fatalf("connect through the relay: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = inW.Close()
		select {
		case <-relayDone:
		case <-time.After(10 * time.Second):
			t.Error("the relay did not end after its client closed")
		}
	})
	return cs
}

// One shared server answers clients of two repositories, each from its own
// index, and a second client of a repository reuses its runtime.
func TestSharedServerServesTwoClients(t *testing.T) {
	a, b := twoProjects(t)
	sock := sharedSocketForTest(t)
	s := startSharedForTest(t, globalFor(t, a, ""), sock)

	ca := relayClient(t, sock, a)
	cb := relayClient(t, sock, b)
	if text := overviewText(t, ca); !strings.Contains(text, "alphaproj") || strings.Contains(text, "betaproj") {
		t.Fatalf("client of alpha got:\n%s", text)
	}
	if text := overviewText(t, cb); !strings.Contains(text, "betaproj") || strings.Contains(text, "alphaproj") {
		t.Fatalf("client of beta got:\n%s", text)
	}
	ca2 := relayClient(t, sock, a)
	if text := overviewText(t, ca2); !strings.Contains(text, "alphaproj") {
		t.Fatalf("second client of alpha got:\n%s", text)
	}
	if n := s.pool.Len(); n != 2 {
		t.Errorf("the pool holds %d runtimes for three clients of two repositories, want 2", n)
	}
	if n := s.builds.Load(); n != 2 {
		t.Errorf("%d runtimes were built for three clients of two repositories, want 2", n)
	}
}

// The socket, and the directory it is in, are the user's alone; a second
// server on a live socket is refused, and a stale socket is replaced.
func TestSharedSocketOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits do not apply on Windows; the profile directory's ACL does")
	}
	sock := sharedSocketForTest(t)
	ln, err := listenShared(sock)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
		t.Errorf("socket mode %v, want a socket with 0600", fi.Mode())
	}
	di, err := os.Stat(filepath.Dir(sock))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("socket directory mode %v, want 0700", di.Mode().Perm())
	}
	if ln2, err := listenShared(sock); err == nil {
		_ = ln2.Close()
		t.Fatal("a second shared server started on a live socket")
	}
	// A server that died leaves its socket file behind.
	stale := sock + ".stale"
	sl, err := listenShared(stale)
	if err != nil {
		t.Fatal(err)
	}
	sl.(interface{ SetUnlinkOnClose(bool) }).SetUnlinkOnClose(false)
	_ = sl.Close()
	if _, err := os.Lstat(stale); err != nil {
		t.Fatalf("the stale socket was not left behind: %v", err)
	}
	sl2, err := listenShared(stale)
	if err != nil {
		t.Fatalf("a stale socket was not replaced: %v", err)
	}
	_ = sl2.Close()
	_ = ln.Close()
}

// With no shared server running, the relay starts one and waits for it.
func TestRelayStartsDaemon(t *testing.T) {
	a, _ := twoProjects(t)
	sock := sharedSocketForTest(t)
	g := globalFor(t, a, "")
	var started atomic.Int32
	prev := startSharedDaemon
	startSharedDaemon = func(path string) error {
		started.Add(1)
		go func() {
			time.Sleep(200 * time.Millisecond) // the relay must wait, not fail
			startSharedForTest(t, g, path)
		}()
		return nil
	}
	t.Cleanup(func() { startSharedDaemon = prev })

	cs := relayClient(t, sock, a)
	if text := overviewText(t, cs); !strings.Contains(text, "alphaproj") {
		t.Fatalf("client through a started server got:\n%s", text)
	}
	if n := started.Load(); n != 1 {
		t.Errorf("the relay started the server %d times, want 1", n)
	}
	// A second relay finds it running.
	cs2 := relayClient(t, sock, a)
	if text := overviewText(t, cs2); !strings.Contains(text, "alphaproj") {
		t.Fatalf("second client got:\n%s", text)
	}
	if n := started.Load(); n != 1 {
		t.Errorf("the relay started the server %d times with one running, want 1", n)
	}
}

// A repository with no index is refused at the hello, and the relay says why.
func TestRelayReportsRefusedRepository(t *testing.T) {
	a, _ := twoProjects(t)
	sock := sharedSocketForTest(t)
	startSharedForTest(t, globalFor(t, a, ""), sock)
	empty := t.TempDir()
	err := relayShared(context.Background(), sock, empty, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "index") {
		t.Fatalf("relay for a repository with no index: %v, want an error naming the index", err)
	}
}
