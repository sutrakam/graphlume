package cli

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/lockfile"
	"github.com/sutrakam/graphlume/internal/multirepo"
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

// sharedTestOpts are the tool-shaping options the tests' shared servers run
// with, and sharedTestFlags the matching flags their relays send.
var sharedTestOpts = agentServerOptions{Profile: config.MCPFull, CheckEdits: true}

var sharedTestFlags = sharedFlagsOf(sharedTestOpts)

// startSharedForTest runs a shared server for g on sock until the test ends.
func startSharedForTest(t *testing.T, g *Global, sock string) *sharedServer {
	t.Helper()
	return startSharedWith(t, g, sock, sharedTestOpts)
}

// startSharedWith runs a shared server with opts for g on sock until the
// test ends.
func startSharedWith(t *testing.T, g *Global, sock string, opts agentServerOptions) *sharedServer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := listenShared(sock)
	if err != nil {
		t.Fatal(err)
	}
	s := newSharedServer(ctx, g, opts, multirepo.RuntimePoolConfig{}, 0)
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
	return relayClientFlags(t, sock, root, sharedTestFlags)
}

// relayClientFlags is relayClient for a relay sending flags.
func relayClientFlags(t *testing.T, sock, root string, flags sharedFlags) *sdk.ClientSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	relayDone := make(chan error, 1)
	go func() {
		err := relayShared(context.Background(), sock, root, flags, inR, outW, nil)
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
		// Permission bits do not apply; the socket's owner-only door is the
		// user's profile directory, whose ACL admits the user alone.
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		p, err := sharedSocketPath()
		if err != nil {
			t.Fatal(err)
		}
		if rel, err := filepath.Rel(home, p); err != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("the shared socket %s is outside the user's profile %s", p, home)
		}
		return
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
	startSharedDaemon = func(path string, flags sharedFlags) error {
		started.Add(1)
		if flags != sharedTestFlags {
			t.Errorf("the relay started the server with %+v, want its own flags %+v", flags, sharedTestFlags)
		}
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

// A repository with no index is served as plain `serve` serves it: the client
// sees a running server whose answers say what to run, and which uses the
// index once there is one. Refused at the hello, the relay only exited.
func TestSharedServerAnswersForARepositoryWithNoIndex(t *testing.T) {
	a, b := twoProjects(t)
	sock := sharedSocketForTest(t)
	startSharedForTest(t, globalFor(t, a, ""), sock)
	db := globalFor(t, b, b).DBPath()
	if err := os.Rename(db, db+".away"); err != nil {
		t.Fatal(err)
	}
	cs := relayClient(t, sock, b)
	if text := overviewText(t, cs); !strings.Contains(text, "no index yet") {
		t.Fatalf("a client of a repository with no index got:\n%s", text)
	}
	if err := os.Rename(db+".away", db); err != nil {
		t.Fatal(err)
	}
	if text := overviewText(t, cs); !strings.Contains(text, "betaproj") {
		t.Fatalf("the same client once the index exists got:\n%s", text)
	}
}

// An index that does not open is explained in every answer, too.
func TestSharedServerExplainsAnIndexThatDoesNotOpen(t *testing.T) {
	a, b := twoProjects(t)
	db := globalFor(t, b, b).DBPath()
	raw, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE schema_migrations SET version = version + 1000 WHERE version = (SELECT max(version) FROM schema_migrations)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	sock := sharedSocketForTest(t)
	startSharedForTest(t, globalFor(t, a, ""), sock)
	if text := overviewText(t, relayClient(t, sock, b)); !strings.Contains(text, "newer graphlume") {
		t.Fatalf("a client of an index this build cannot open got:\n%s", text)
	}
}

// A relay whose flags differ from the running server's is refused, and told
// which flag differs: a --read-only client never gets the edit tool of a
// server another client started with --allow-edits.
func TestRelayRefusesOtherFlags(t *testing.T) {
	a, _ := twoProjects(t)
	sock := sharedSocketForTest(t)
	edits := sharedTestOpts
	edits.AllowEdits = true
	startSharedWith(t, globalFor(t, a, ""), sock, edits)

	ro := sharedTestFlags
	ro.ReadOnly = true
	err := relayShared(context.Background(), sock, a, ro, strings.NewReader(""), io.Discard, nil)
	if err == nil {
		t.Fatal("a --read-only relay was served by a server that allows edits")
	}
	for _, want := range []string{"--read-only", "--allow-edits"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not name %s", err, want)
		}
	}
}

// A relative --audit-log is passed on as the client gave it, to be taken
// from each repository's root as plain stdio serve takes it: one committed
// .mcp.json then names the same flag in every repository, wherever the agent
// starts. GRAPHLUME's audit variable is passed on as the flag.
func TestSharedRelayFlagsResolveAuditLog(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv(auditLogEnv, "")
	f, err := sharedRelayFlags("", "", "./.graphlume/audit.jsonl", false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(".graphlume", "audit.jsonl"); f.AuditLog != want {
		t.Errorf("audit log %q, want %q", f.AuditLog, want)
	}
	t.Setenv(auditLogEnv, "env.jsonl")
	f, err = sharedRelayFlags("", "", "", false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if f.AuditLog != "env.jsonl" {
		t.Errorf("audit log from the environment %q, want env.jsonl", f.AuditLog)
	}
	abs := filepath.Join(dir, "a.jsonl")
	if f, err = sharedRelayFlags("", "", abs, false, false, true); err != nil || f.AuditLog != abs {
		t.Errorf("absolute audit log %q (%v), want %q", f.AuditLog, err, abs)
	}
}

// sharedBenchClients and sharedBenchServerLimit are card 7.12's bench:
// thirty clients over two repositories. The shared server and the relays'
// copying stay in one process here and must hold under
// sharedBenchServerLimit of live memory (measured: about 50 MB live, 85 MB
// taken from the system). In real use each relay is a process of its own;
// TestSharedThirtyRelayProcessesMemory measures that, against the card's
// 600 MB in all (measured on darwin/arm64: about 16 MB a slim relay, 560 MB
// in all, against about 2.7 GB with one whole server per client).
const (
	sharedBenchClients     = 30
	sharedBenchServerLimit = 100 << 20
)

// Thirty clients share one server's two runtimes, and the memory the server
// and every relay hold stays under the bench's limit: a session costs its
// buffers, not a copy of its repository's index.
func TestSharedServerThirtyClientsMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("memory bench")
	}
	a, b := twoProjects(t)
	sock := sharedSocketForTest(t)
	// What the process holds before the server starts is not the server's:
	// earlier tests in the package leave caches and goroutines behind, so a
	// full package run measured 258 MB live where this test alone holds 50.
	// The bench measures what the server and its relays add to it.
	base := heapAndStacksInUse()
	s := startSharedForTest(t, globalFor(t, a, ""), sock)
	for i := range sharedBenchClients {
		root := a
		if i%2 == 1 {
			root = b
		}
		if text := overviewText(t, relayClient(t, sock, root)); text == "" {
			t.Fatalf("client %d got an empty overview", i)
		}
	}
	if n := s.builds.Load(); n != 2 {
		t.Errorf("%d runtimes were built for %d clients of two repositories, want 2", n, sharedBenchClients)
	}
	// Live memory, not what the process ever took: earlier tests in the
	// package raise the latter.
	after := heapAndStacksInUse()
	live := uint64(0)
	if after > base {
		live = after - base
	}
	t.Logf("%d clients: %d MB live (%d MB before the server started)", sharedBenchClients, live>>20, base>>20)
	if live >= sharedBenchServerLimit {
		t.Errorf("%d clients hold %d MB, want under %d MB", sharedBenchClients, live>>20, sharedBenchServerLimit>>20)
	}
}

// heapAndStacksInUse is the heap and stacks in use after a collection.
func heapAndStacksInUse() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapInuse + m.StackInuse
}

// A relay runs again with a small runtime (one processor, a tight heap
// goal, no allocation sampling), and the environment it hands on, to the
// shared server it starts, is the user's own again.
func TestSlimRelayEnv(t *testing.T) {
	orig := []string{"HOME=/h", "GODEBUG=x=1", "GOGC=off"}
	slim := slimRelayEnv(orig)
	want := map[string]string{"GOMAXPROCS": "1", "GOGC": "20", "GODEBUG": "x=1,memprofilerate=0", "HOME": "/h"}
	got := map[string]string{}
	for _, kv := range slim {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = v
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s=%q in the relay's environment, want %q", k, got[k], v)
		}
	}
	if got[sharedRelayEnv] == "" {
		t.Errorf("the relay's environment does not record that it is slim: %v", slim)
	}
	back, ok := restoreRelayEnv(slim)
	if !ok {
		t.Fatal("a slim environment was not recognised")
	}
	sortedBack := append([]string(nil), back...)
	slices.Sort(sortedBack)
	sortedOrig := append([]string(nil), orig...)
	slices.Sort(sortedOrig)
	if !slices.Equal(sortedBack, sortedOrig) {
		t.Errorf("restored %v, want %v", back, orig)
	}
	if _, ok := restoreRelayEnv(orig); ok {
		t.Error("an environment never made slim was taken for one")
	}
}

// Two shared servers starting together must not both remove a stale socket:
// the second removal would unlink the socket the first just bound. The
// stale check, the removal and the bind happen under one lock beside the
// socket, so a server waits while another holds it.
func TestListenSharedWaitsForStartLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stale sockets are replaced the same way; the lock is tested on Unix")
	}
	sock := sharedSocketForTest(t)
	sl, err := listenShared(sock)
	if err != nil {
		t.Fatal(err)
	}
	sl.(interface{ SetUnlinkOnClose(bool) }).SetUnlinkOnClose(false)
	_ = sl.Close()
	held, err := lockfile.TryLock(sharedStartLock(sock))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		ln, err := listenShared(sock)
		if err == nil {
			t.Cleanup(func() { _ = ln.Close() })
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("listenShared returned (%v) while another server held the start lock", err)
	case <-time.After(300 * time.Millisecond):
	}
	_ = held.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("listenShared after the lock was released: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("listenShared did not take the released lock")
	}
	c, err := dialShared(sock)
	if err != nil {
		t.Fatalf("the new server is not reachable on its socket: %v", err)
	}
	_ = c.Close()
}

// sharedTestRelayEnv names the socket and root a test binary re-run as a
// relay serves (see runTestRelayChild).
const sharedTestRelayEnv = "GRAPHLUME_TEST_SHARED_RELAY"

// runTestRelayChild runs this test binary as a stdio relay when TestMain
// finds sharedTestRelayEnv set, and reports whether it did.
func runTestRelayChild() bool {
	v := os.Getenv(sharedTestRelayEnv)
	if v == "" {
		return false
	}
	sock, root, _ := strings.Cut(v, "\n")
	if err := relayShared(context.Background(), sock, root, sharedTestFlags, os.Stdin, os.Stdout, nil); err != nil {
		_, _ = os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
	os.Exit(0)
	return true
}

// sharedBenchTotalLimit is card 7.12's target: thirty clients, with every
// relay a process of its own, under 600 MB in all.
const sharedBenchTotalLimit = 600 << 20

// Thirty clients, each through a relay process of its own started the way
// `serve --shared` re-runs itself (slimRelayEnv), use under 600 MB in total:
// the relays' private memory, the shared server's live memory, and one more
// relay's worth for the server process's own start-up cost.
func TestSharedThirtyRelayProcessesMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("memory bench")
	}
	if raceEnabled {
		t.Skip("the race detector multiplies every process's memory; CI runs this test on its own without it")
	}
	if runningTranslated() {
		t.Skip("this test binary runs translated (Rosetta), whose memory is not a native build's")
	}
	if _, err := privateMemory(os.Getpid()); err != nil {
		t.Skipf("no per-process private memory on this machine: %v", err)
	}
	// The server runs in this process, which holds whatever the tests before
	// this one left: its memory is what it grows by, not the process's total.
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	a, b := twoProjects(t)
	sock := sharedSocketForTest(t)
	startSharedForTest(t, globalFor(t, a, ""), sock)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pids := make([]int, 0, sharedBenchClients)
	for i := range sharedBenchClients {
		root := a
		if i%2 == 1 {
			root = b
		}
		cmd := exec.Command(exe, "-test.run=^$")
		cmd.Env = append(slimRelayEnv(os.Environ()), sharedTestRelayEnv+"="+sock+"\n"+root)
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		cs, err := sdk.NewClient(&sdk.Implementation{Name: "relay-bench", Version: "1"}, nil).
			Connect(ctx, &sdk.IOTransport{Reader: out, Writer: in}, nil)
		cancel()
		if err != nil {
			t.Fatalf("client %d: connect through its relay process: %v", i, err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		if text := overviewText(t, cs); text == "" {
			t.Fatalf("client %d got an empty overview", i)
		}
		pids = append(pids, cmd.Process.Pid)
	}
	var relays, most uint64
	for _, pid := range pids {
		n, err := privateMemory(pid)
		if err != nil {
			t.Fatal(err)
		}
		relays += n
		most = max(most, n)
	}
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	server := (m.HeapInuse - min(m.HeapInuse, before.HeapInuse)) + (m.StackInuse - min(m.StackInuse, before.StackInuse)) + most
	total := relays + server
	t.Logf("%d relay processes: %d MB (largest %d MB); server: %d MB; total %d MB against %d MB",
		len(pids), relays>>20, most>>20, server>>20, total>>20, uint64(sharedBenchTotalLimit)>>20)
	if total >= sharedBenchTotalLimit {
		t.Errorf("%d clients use %d MB in total, want under %d MB", len(pids), total>>20, sharedBenchTotalLimit>>20)
	}
}

// privateMemory is the memory process pid holds for itself alone: its
// physical footprint on macOS (as footprint(1) reports it), its private
// pages on Linux.
func privateMemory(pid int) (uint64, error) {
	switch runtime.GOOS {
	case "linux":
		b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "smaps_rollup"))
		if err != nil {
			return 0, err
		}
		var total uint64
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) == 3 && (f[0] == "Private_Clean:" || f[0] == "Private_Dirty:") {
				kb, _ := strconv.ParseUint(f[1], 10, 64)
				total += kb << 10
			}
		}
		return total, nil
	case "darwin":
		out, err := exec.Command("footprint", "-f", "bytes", strconv.Itoa(pid)).Output()
		if err != nil {
			return 0, err
		}
		_, after, ok := strings.Cut(string(out), "Footprint: ")
		if !ok {
			return 0, errors.New("footprint printed no footprint")
		}
		n, _, _ := strings.Cut(after, " ")
		return strconv.ParseUint(n, 10, 64)
	}
	return 0, errors.New("not measured on " + runtime.GOOS)
}
