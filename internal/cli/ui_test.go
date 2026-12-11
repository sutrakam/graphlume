package cli

import (
	stdctx "context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/internal/uihub"

	"github.com/spf13/cobra"
)

// `graphlume ui` is the one command whose defaults are a security decision, so
// most of what is worth testing here is about the bind address and about the
// command actually serving what it claims to serve.

func TestUILoopbackDetection(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"127.0.0.1": true,
		"127.5.5.5": true,
		"::1":       true,
		"[::1]":     true,
		"localhost": true,
		"LOCALHOST": true,
		// Empty binds every interface; the commands default it to loopback
		// before they ask.
		"":            false,
		"0.0.0.0":     false,
		"::":          false,
		"10.0.0.5":    false,
		"192.168.1.9": false,
		// An unresolvable name is treated as NOT loopback: when the answer is
		// unknown, the safe assumption is the one that keeps the Host guard on.
		"some-host-that-does-not-resolve": false,
	}
	for host, want := range cases {
		if got := isLoopbackAddr(host); got != want {
			t.Errorf("isLoopbackAddr(%q) = %v, want %v", host, got, want)
		}
	}
}

// The hub and Studio once waited for their context after Serve failed, so a
// listener that broke left the command hanging with nothing serving.
func TestServeUntilDoneReturnsWhenServeFails(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close() // Serve fails at once on a closed listener
	done := make(chan error, 1)
	go func() {
		// A context nobody cancels, as when no signal ever comes.
		done <- serveUntilDone(stdctx.Background(), &http.Server{ReadHeaderTimeout: time.Second}, ln, func(error) {})
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a failed Serve was reported as a clean stop")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serveUntilDone is still waiting after Serve failed")
	}
}

func TestServeUntilDoneStopsCleanlyOnCancel(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	done := make(chan error, 1)
	go func() { done <- serveUntilDone(ctx, &http.Server{ReadHeaderTimeout: time.Second}, ln, func(error) {}) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("a cancelled serve returned %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serveUntilDone did not stop on cancel")
	}
}

func TestUIDisplayURLRewritesWildcardBinds(t *testing.T) {
	t.Parallel()
	addr := &net.TCPAddr{IP: net.IPv4zero, Port: 4321}
	for _, host := range []string{"0.0.0.0", "::", "[::]", ""} {
		got := displayURL(host, addr)
		if !strings.Contains(got, "localhost:4321") {
			t.Errorf("displayURL(%q) = %q, want a pasteable localhost URL", host, got)
		}
	}
	if got := displayURL("127.0.0.1", addr); got != "http://127.0.0.1:4321/" {
		t.Errorf("displayURL(127.0.0.1) = %q", got)
	}
}

func TestUIPrintURLUsesLoopbackByDefault(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	out, err := runUICommand(t, dir, "--print-url")
	if err != nil {
		t.Fatalf("ui --print-url: %v", err)
	}
	// The default must be loopback. If this ever becomes 0.0.0.0 the portal
	// starts publishing an entire codebase's structure to the network the
	// moment someone runs it on a shared machine.
	if !strings.Contains(out, "http://127.0.0.1:7777/") {
		t.Errorf("default URL = %q, want http://127.0.0.1:7777/", strings.TrimSpace(out))
	}
}

// --print-url names only a URL the portal would serve on: a host it refuses
// to bind is refused here too.
func TestUIPrintURLRefusesANonLoopbackHost(t *testing.T) {
	isolateHome(t)
	if out, err := runUICommand(t, t.TempDir(), "--host", "0.0.0.0", "--print-url"); err == nil {
		t.Fatalf("ui --host 0.0.0.0 --print-url printed %q", strings.TrimSpace(out))
	}
}

func TestUIRejectsAnOutOfRangePort(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	if _, err := runUICommand(t, dir, "--port", "70000"); err == nil {
		t.Fatal("--port 70000 was accepted")
	}
}

func TestUIWithoutAnIndexNamesTheFix(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	_, err := runUICommand(t, dir)
	if err == nil {
		t.Fatal("ui started against a directory with no index")
	}
	// There is no database to open at all here, so the guidance has to come
	// from the command.
	if !strings.Contains(err.Error(), "graphlume init") || !strings.Contains(err.Error(), "graphlume index") {
		t.Errorf("error does not name the fix: %v", err)
	}
}

// The portal has no login, so it is never served beyond this machine.
func TestUIRefusesANonLoopbackHost(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	seedIndex(t, dir)
	for _, args := range [][]string{
		{"--host", "0.0.0.0", "--port", "0"},
		{"--host", "192.168.1.9", "--port", "0"},
	} {
		if _, err := runUICommand(t, dir, args...); err == nil {
			t.Errorf("ui %v was accepted", args)
		}
	}
}

// TestUIServesTheReadOnlyPortalOverAnEphemeralPort starts the real command
// against a real (empty but committed) index and drives it over HTTP.
//
// This is the only test that proves the wiring: that the CLI opens the index,
// mounts the tool endpoint behind the page, binds where it says it binds, and
// answers.
func TestUIServesTheReadOnlyPortalOverAnEphemeralPort(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	seedIndex(t, dir)

	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	defer cancel()

	buf := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- execUI(ctx, dir, buf, "--foreground", "--port", "0", "--json") }()

	url := waitForURL(t, buf)
	token := loginToken(t, buf.String())

	// The page and its assets are served from the binary.
	if body := getText(t, url); !strings.Contains(body, "<title>GraphLume") {
		t.Error("the served page is not the portal")
	}
	if code := statusOf(t, http.MethodPost, url); code != http.StatusMethodNotAllowed {
		t.Errorf("POST / returned %d, want 405: the portal's pages are read-only", code)
	}

	// The tool endpoint every page reads from answers, and lists the tools.
	var index map[string]any
	getJSON(t, url+"api/v1", &index, token)
	if index == nil {
		t.Fatal("the tool endpoint returned nothing")
	}
	var tools any
	getJSON(t, url+"api/v1/tools", &tools, token)
	if tools == nil {
		t.Error("the tool endpoint lists no tools")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ui exited with %v, want a clean shutdown on context cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ui did not shut down within 10s of cancellation")
	}
}

// ---------------------------------------------------------------- helpers

// runUICommand runs `ui` to completion and returns stdout. Only for the flag
// paths that do not listen.
func runUICommand(t *testing.T, project string, args ...string) (string, error) {
	t.Helper()
	buf := &syncBuffer{}
	err := execUI(stdctx.Background(), project, buf, args...)
	return buf.String(), err
}

// execUI builds the minimal command tree `ui` needs.
//
// A hand-built root rather than NewRoot(): registering the command in root.go is
// somebody else's change, and a test that depended on it would fail for a reason
// that has nothing to do with this command. The persistent --json flag is
// declared here because the real root declares it, and `ui` reads Global.JSON.
func execUI(ctx stdctx.Context, project string, out io.Writer, args ...string) error {
	g := &Global{Project: project}
	root := &cobra.Command{Use: "graphlume-test", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&g.JSON, "json", false, "emit machine-readable JSON on stdout")
	cmd := newUICmd(g)
	root.AddCommand(cmd)
	if err := g.setup(cmd); err != nil {
		return err
	}
	root.SetOut(out)
	root.SetErr(out)
	root.SetArgs(append([]string{"ui"}, args...))
	return root.ExecuteContext(ctx)
}

// seedIndex creates a migrated store with one committed run, which is the
// minimum a reader can point the portal at.
func seedIndex(t *testing.T, project string) {
	t.Helper()
	ctx := stdctx.Background()
	dir := filepath.Join(project, IndexDir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(dir, IndexFile)})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := store.Migrate(ctx, db.DB, time.Now().Unix); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO index_runs (status, committed, started_unix, finished_unix, accuracy_mode)
		VALUES ('ready', 1, ?, ?, 'fast')`, time.Now().Unix(), time.Now().Unix()); err != nil {
		t.Fatalf("insert run: %v", err)
	}
}

// loginToken is the hub token in the startup JSON's login_url.
func loginToken(t *testing.T, out string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("startup JSON %q: %v", out, err)
	}
	lu, _ := m["login_url"].(string)
	u, err := neturl.Parse(lu)
	if err != nil || u.Query().Get("hub_token") == "" {
		t.Fatalf("login_url %q carries no hub token", lu)
	}
	return u.Query().Get("hub_token")
}

// waitForURL polls the command's JSON output for the address it bound to. The
// port is ephemeral, so the listener is the only thing that knows it.
func waitForURL(t *testing.T, buf *syncBuffer) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var m map[string]any
		if err := json.Unmarshal([]byte(buf.String()), &m); err == nil {
			if u, ok := m["url"].(string); ok && u != "" {
				if m["read_only"] != true {
					t.Errorf("startup JSON does not report read_only: %v", m)
				}
				if m["loopback"] != true {
					t.Errorf("a default bind reported loopback=%v", m["loopback"])
				}
				return u
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("ui never printed a URL; output so far: %q", buf.String())
	return ""
}

// getJSON reads url as JSON; a token, when given, is sent as the hub token,
// which the hub's project reads need.
func getJSON(t *testing.T, url string, v any, token ...string) {
	t.Helper()
	body := getText(t, url, token...)
	if err := json.Unmarshal([]byte(body), v); err != nil {
		t.Fatalf("GET %s: decode %q: %v", url, body, err)
	}
}

func getText(t *testing.T, url string, token ...string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("request %s: %v", url, err)
	}
	for _, tok := range token {
		req.Header.Set(uihub.HubAuthHeader, tok)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d, body %s", url, res.StatusCode, body)
	}
	return string(body)
}

func statusOf(t *testing.T, method, url string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

// syncBuffer is a bytes.Buffer the test can read while the command writes.
// Without the lock this is a data race the -race gate would (correctly) fail on.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestUIOpenOpensTheServedURL: --open hands the browser the URL the portal is
// already listening on. Not parallel: it replaces the package's launcher.
func TestUIOpenOpensTheServedURL(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	opened := make(chan string, 1)
	was := openBrowser
	openBrowser = func(u string) { opened <- u }
	t.Cleanup(func() { openBrowser = was })

	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	defer cancel()
	buf := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- execUI(ctx, dir, buf, "--foreground", "--port", "0", "--json", "--open") }()

	url := waitForURL(t, buf)
	select {
	case got := <-opened:
		// The hub's login with a one-time code that leads on to the page:
		// never the hub token, which a browser's arguments would expose.
		pu, _ := neturl.Parse(url)
		base := pu.Scheme + "://" + pu.Host
		if strings.Contains(got, "hub_token") || !strings.HasPrefix(got, base+"/login?code=") {
			t.Errorf("--open opened %q, the portal is at %q", got, url)
		}
		if body := getText(t, got); !strings.Contains(body, "<title>GraphLume") {
			t.Error("the opened URL does not serve the portal")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("--open opened nothing")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ui exited with %v", err)
	}
}

// TestUIWithoutOpenOpensNothing: the browser is opened only when asked.
func TestUIWithoutOpenOpensNothing(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	was := openBrowser
	openBrowser = func(u string) { t.Errorf("opened %s without --open", u) }
	t.Cleanup(func() { openBrowser = was })

	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	buf := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- execUI(ctx, dir, buf, "--foreground", "--port", "0", "--json") }()
	_ = waitForURL(t, buf)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ui exited with %v", err)
	}
}

// TestUIPortComesFromTheFlagThenTheEnvironment: --port wins, then
// GRAPHLUME_UI_PORT, then 7777; a bad value is refused, not ignored.
func TestUIPortComesFromTheFlagThenTheEnvironment(t *testing.T) {
	t.Setenv("GRAPHLUME_UI_PORT", "")
	if p, err := uiPort(defaultUIPort, false); err != nil || p != defaultUIPort {
		t.Errorf("default: %d %v", p, err)
	}
	t.Setenv("GRAPHLUME_UI_PORT", "8088")
	if p, err := uiPort(defaultUIPort, false); err != nil || p != 8088 {
		t.Errorf("environment: %d %v", p, err)
	}
	if p, err := uiPort(9000, true); err != nil || p != 9000 {
		t.Errorf("flag over environment: %d %v", p, err)
	}
	t.Setenv("GRAPHLUME_UI_PORT", "http")
	if _, err := uiPort(defaultUIPort, false); err == nil {
		t.Error("a non-number was accepted")
	}
	t.Setenv("GRAPHLUME_UI_PORT", "70000")
	if _, err := uiPort(defaultUIPort, false); err == nil {
		t.Error("an out-of-range port was accepted")
	}
}

func TestUIOpenURLCarriesNoToken(t *testing.T) {
	parallelTest(t)
	url := hubOpenURL(t.TempDir(), "http://127.0.0.1:7777/p/demo/")
	if strings.Contains(url, "hub_token") || !strings.Contains(url, "/login?code=") {
		t.Fatal(url)
	}
	if !strings.HasPrefix(url, "http://127.0.0.1:7777/login?code=") || !strings.Contains(url, "next=%2Fp%2Fdemo%2F") {
		t.Fatal(url)
	}
}

// The port default is printed by the flag machinery, so the usage text must not
// repeat it; --background is a no-op kept only so old scripts keep working.
func TestUIHelpSingleDefault(t *testing.T) {
	t.Parallel()
	cmd := newUICmd(&Global{})
	port := cmd.Flags().Lookup("port")
	if port == nil {
		t.Fatal("ui has no --port flag")
	}
	help := cmd.Flags().FlagUsages()
	var line string
	for _, l := range strings.Split(help, "\n") {
		if strings.Contains(l, "--port") {
			line = l
		}
	}
	if n := strings.Count(line, "7777"); n != 1 {
		t.Fatalf("--port help mentions the default %d times, want once: %q", n, line)
	}
	if strings.Count(line, "default") != 1 {
		t.Fatalf("--port help says default more than once: %q", line)
	}
	bg := cmd.Flags().Lookup("background")
	if bg == nil || bg.Deprecated == "" {
		t.Fatal("--background is not marked deprecated")
	}
	if !bg.Hidden {
		t.Fatal("deprecated --background should be hidden from help")
	}
}
