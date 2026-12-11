package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// One server per user for every stdio client: `serve --shared`.
//
// A stdio server per client holds its own copy of everything: the index's
// memory map and page cache, the semantic model, the edit checker's writer.
// Thirty agent windows over a handful of repositories held about 2.7 GB,
// most of it the same repositories opened many times.
//
// With --shared, the process a client launches is a relay: it connects to
// the user's shared server on a Unix socket (~/.graphlume/run/serve.sock,
// mode 0600 in a 0700 directory), starting the server when none answers,
// says which repository it is for, and then copies the client's stdin and
// stdout to and from the socket. The shared server holds one runtime per
// repository in a multirepo.Pool (so one index handle and one writer per
// repository, whatever the number of clients), one copy of the semantic
// model, and gives every connection its own MCP session over the
// repository's runtime.
//
// The socket is the only door, and only its owner can open it: a request on
// it is the user's own, as on stdio. Windows has Unix sockets too (Windows
// 10 1803 on); the socket there sits in the user's profile, which only the
// user can reach.

// sharedHello is the first line a relay writes: the repository it serves.
type sharedHello struct {
	Root string `json:"root"`
}

// sharedAck is the shared server's one-line answer to the hello. Error is
// empty when the session is open.
type sharedAck struct {
	OK    bool   `json:"ok,omitempty"`
	Error string `json:"error,omitempty"`
}

const (
	// sharedHelloMax bounds the hello line.
	sharedHelloMax = 64 << 10
	// sharedHelloWait bounds how long a connection may take to say hello.
	sharedHelloWait = 10 * time.Second
	// sharedStartWait bounds how long a relay waits for a server it started.
	sharedStartWait = 15 * time.Second
	// sharedIdleExit is how long a started shared server stays up with no
	// client before it exits and gives its memory back.
	sharedIdleExit = 30 * time.Minute
)

// sharedSocketPath is the user's shared server socket.
func sharedSocketPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, multirepo.GlobalRegistryDir, "run", "serve.sock"), nil
}

// listenShared listens on path, creating its directory private to the user
// and the socket readable and writable by the user alone. A socket another
// server still answers on is refused; one left by a server that died is
// replaced.
func listenShared(path string) (net.Listener, error) {
	if err := safefile.MkdirPrivate(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("shared server directory: %w", err)
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket; remove it to start a shared server", path)
		}
		if c, derr := dialShared(path); derr == nil {
			_ = c.Close()
			return nil, fmt.Errorf("a shared server already answers on %s", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove the stale socket %s: %w", path, err)
		}
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	ln.SetUnlinkOnClose(true)
	// The directory already keeps others out; the mode is the second lock.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

func dialShared(path string) (net.Conn, error) {
	return net.DialTimeout("unix", path, 2*time.Second)
}

// sharedServer is the user's one server behind `serve --shared`.
type sharedServer struct {
	ctx    context.Context
	cancel context.CancelFunc
	g      *Global
	opts   agentServerOptions
	pool   *multirepo.Pool
	models *semanticModels
	log    *slog.Logger
	idle   time.Duration // 0: never exit for want of clients

	mu     sync.Mutex
	active int
	timer  *time.Timer

	// builds counts the runtimes opened, for tests.
	builds atomic.Int64
}

func newSharedServer(ctx context.Context, g *Global, opts agentServerOptions, poolCfg multirepo.RuntimePoolConfig, idle time.Duration) *sharedServer {
	ctx, cancel := context.WithCancel(ctx)
	// Every client is this user's own, as over stdio; but a session is one
	// connection, not the process.
	opts.ListAllProjects = true
	opts.SessionMode = devmcp.SessionModeSDK
	s := &sharedServer{ctx: ctx, cancel: cancel, g: g, opts: opts, models: newSemanticModels(), log: g.Log(), idle: idle}
	s.pool = multirepo.NewPool(poolCfg, s.build)
	return s
}

// Close closes every open runtime.
func (s *sharedServer) Close() {
	s.cancel()
	s.pool.Close()
}

// build opens the runtime of the repository at root, the pool key.
func (s *sharedServer) build(_ context.Context, root string) (*multirepo.Runtime, error) {
	cfg, err := config.Load(root)
	if err != nil {
		return nil, err
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = filepath.Base(root)
	}
	g := s.g.cloneForBackground(0, false)
	g.background = false
	g.Project, g.cfg, g.dbOverride = root, cfg, ""
	g.semModels = s.models
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("%s has no index yet: run 'graphlume init && graphlume index && graphlume resolve' there", root)
	}
	// Taken before the open, so a swap during it is noticed at the next
	// session.
	gen := store.CurrentGeneration(dbPath)
	srv, stop, err := openAgentServer(s.ctx, g, s.opts)
	if err != nil {
		return nil, err
	}
	s.builds.Add(1)
	return &multirepo.Runtime{
		Value: srv,
		Bytes: multirepo.EstimateIndexBytes(dbPath),
		Stale: gen.Replaced,
		Close: stop,
	}, nil
}

// Serve answers connections on ln until the server's context ends, or it
// has had no client for its idle time.
func (s *sharedServer) Serve(ln net.Listener) error {
	go func() {
		<-s.ctx.Done()
		_ = ln.Close()
	}()
	s.touch(0)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.ctx.Err() != nil {
				return nil
			}
			return err
		}
		s.touch(1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer s.touch(-1)
			s.handle(conn)
		}()
	}
}

// touch counts a connection in or out and arms the idle exit when none is
// left.
func (s *sharedServer) touch(delta int) {
	if s.idle <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active += delta
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.active == 0 {
		s.timer = time.AfterFunc(s.idle, func() {
			s.mu.Lock()
			idle := s.active == 0
			s.mu.Unlock()
			if idle {
				s.log.Info("shared server: no clients; exiting", "idle", s.idle)
				s.cancel()
			}
		})
	}
}

// handle reads a connection's hello, holds its repository's runtime and
// runs one MCP session on the connection.
func (s *sharedServer) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(s.ctx, func() { _ = conn.Close() })
	defer stop()

	_ = conn.SetReadDeadline(time.Now().Add(sharedHelloWait))
	br := bufio.NewReaderSize(conn, sharedHelloMax)
	line, err := br.ReadSlice('\n')
	if err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	ack := func(a sharedAck) error {
		b, _ := json.Marshal(a)
		_, err := conn.Write(append(b, '\n'))
		return err
	}
	var hello sharedHello
	if err := json.Unmarshal(line, &hello); err != nil || hello.Root == "" || !filepath.IsAbs(hello.Root) {
		_ = ack(sharedAck{Error: "the hello must name the repository's absolute root"})
		return
	}
	root := filepath.Clean(hello.Root)
	// Hold, not Acquire: a session stays open for as long as its client
	// runs, and must not take one of the repository's call slots for it.
	rt, release, err := s.pool.Hold(s.ctx, root)
	if err != nil {
		_ = ack(sharedAck{Error: err.Error()})
		return
	}
	defer release()
	if err := ack(sharedAck{OK: true}); err != nil {
		return
	}
	srv := rt.Value.(*devmcp.Server)
	sess := newStdioSession(conn)
	transport := sessionTransport{
		Transport: &sdk.IOTransport{
			Reader: io.NopCloser(newSessionFilter(br, sess, s.log)),
			Writer: nopWriteCloser{sess.Writer()},
		},
		id: newSharedSessionID(),
	}
	if err := srv.Run(s.ctx, transport); err != nil && s.ctx.Err() == nil &&
		!errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
		s.log.Debug("shared server: session ended", "root", root, "error", err)
	}
}

// sessionTransport gives each connection its own session id, so per-session
// state (source already served, usage counts) is kept per client rather
// than shared by every client of the repository.
type sessionTransport struct {
	sdk.Transport
	id string
}

func (t sessionTransport) Connect(ctx context.Context) (sdk.Connection, error) {
	c, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return sessionConn{Connection: c, id: t.id}, nil
}

type sessionConn struct {
	sdk.Connection
	id string
}

func (c sessionConn) SessionID() string { return c.id }

func newSharedSessionID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "shared-" + hex.EncodeToString(b[:])
}

// startSharedDaemon starts a shared server on path when no server answers
// there. A seam: tests start one in-process.
var startSharedDaemon = spawnSharedServer

// sharedDaemonArgs are the tool-shaping flags the relay that starts the
// shared server passes on to it; a server already running keeps its own.
var sharedDaemonArgs []string

// spawnSharedServer starts `serve --shared --shared-daemon` detached, its
// output in serve.log beside the socket.
func spawnSharedServer(path string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	dir := filepath.Dir(path)
	if err := safefile.MkdirPrivate(dir); err != nil {
		return err
	}
	args := append([]string{"serve", "--shared", "--shared-daemon", "--shared-socket", path}, sharedDaemonArgs...)
	c := exec.Command(exe, args...) //nolint:gosec // G204: this binary, with arguments built here
	c.Dir = dir
	if logf, err := openHubLog(filepath.Join(dir, "serve.log")); err == nil {
		defer func() { _ = logf.Close() }()
		c.Stdout, c.Stderr = logf, logf
	}
	return startDetached(c)
}

// relayShared connects a client's stdin and stdout to the shared server on
// path for the repository at root, starting the server when none answers.
// It returns when either side closes.
func relayShared(ctx context.Context, path, root string, in io.Reader, out io.Writer) error {
	conn, err := dialShared(path)
	if err != nil {
		if serr := startSharedDaemon(path); serr != nil {
			return fmt.Errorf("start the shared server: %w", serr)
		}
		conn, err = waitShared(ctx, path)
		if err != nil {
			return err
		}
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	hello, _ := json.Marshal(sharedHello{Root: root})
	if _, err := conn.Write(append(hello, '\n')); err != nil {
		return fmt.Errorf("shared server: %w", err)
	}
	br := bufio.NewReaderSize(conn, sharedHelloMax)
	line, err := br.ReadSlice('\n')
	if err != nil {
		return fmt.Errorf("shared server closed before answering: %w", err)
	}
	var ack sharedAck
	if err := json.Unmarshal(line, &ack); err != nil {
		return fmt.Errorf("shared server answered %q", line)
	}
	if !ack.OK {
		return fmt.Errorf("shared server: %s", ack.Error)
	}

	go func() {
		_, _ = io.Copy(conn, in)
		// End of the client's input: the server answers what is pending,
		// then ends the session and closes its side.
		if uc, ok := conn.(*net.UnixConn); ok {
			_ = uc.CloseWrite()
		}
	}()
	if _, err := io.Copy(out, br); err != nil && !errors.Is(err, net.ErrClosed) && ctx.Err() == nil {
		return fmt.Errorf("shared server: %w", err)
	}
	return nil
}

// waitShared dials path until a server answers or sharedStartWait passes.
func waitShared(ctx context.Context, path string) (net.Conn, error) {
	deadline := time.Now().Add(sharedStartWait)
	for {
		conn, err := dialShared(path)
		if err == nil {
			return conn, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the shared server did not answer on %s within %s: %w", path, sharedStartWait, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// runSharedServer is `serve --shared --shared-daemon`: the shared server
// itself, until it is idle for sharedIdleExit or the process is stopped.
func runSharedServer(ctx context.Context, g *Global, opts agentServerOptions, path string) error {
	ln, err := listenShared(path)
	if err != nil {
		return err
	}
	s := newSharedServer(ctx, g, opts, multirepo.DefaultRuntimePoolConfig(), sharedIdleExit)
	defer s.Close()
	g.Log().Info("shared server listening", "socket", path)
	return s.Serve(ln)
}
