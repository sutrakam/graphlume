package cli

import (
	"bufio"
	"bytes"
	stdctx "context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/procreg"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/internal/uihub"
)

// A repository the registry does not have yet, whose directory name another
// registered project already uses: --print-url names the ID registration
// will give it, never the other project's page.
func TestUIPrintURLNamesTheIDRegistrationWouldGive(t *testing.T) {
	isolateHome(t)
	other := hubRepo(t, "hub-printdup")
	otherID := registered(t, other, "hub-printdup")
	mine := hubRepo(t, "hub-printdup")

	out, err := runUICommand(t, mine, "--port", "7788", "--print-url")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "/p/"+otherID+"/") {
		t.Fatalf("--print-url named the other project's page:\n%s", out)
	}
	id := registered(t, mine, "hub-printdup")
	if want := "http://127.0.0.1:7788/p/" + url.PathEscape(id) + "/"; !strings.Contains(out, want) {
		t.Errorf("--print-url = %q, want %s (the ID registration gave it)", out, want)
	}
}

// Without an index there is nothing for the hub to serve: the URL is still
// the one the repository will have, and the command says what to run.
func TestUIPrintURLSaysWhenTheRepositoryIsNotIndexedOrAttached(t *testing.T) {
	isolateHome(t)
	bare := filepath.Join(t.TempDir(), "hub-print-bare")
	if err := os.MkdirAll(bare, 0o750); err != nil {
		t.Fatal(err)
	}
	out, err := runUICommand(t, bare, "--print-url")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "no index") || !strings.Contains(out, "graphlume init --index") {
		t.Errorf("an unindexed repository's URL was printed without saying so:\n%s", out)
	}

	indexed := hubRepo(t, "hub-print-detached")
	out, err = runUICommand(t, indexed, "--print-url")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "not attached") {
		t.Errorf("a repository the hub does not serve was printed without saying so:\n%s", out)
	}
}

func TestUIPrintURLJSON(t *testing.T) {
	isolateHome(t)
	dir := hubRepo(t, "hub-print-json")
	id := registered(t, dir, "hub-print-json")
	out, err := runUICommand(t, dir, "--port", "7789", "--print-url", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("--print-url --json is not JSON: %v\n%s", err, out)
	}
	if j["url"] != "http://127.0.0.1:7789/p/"+id+"/" || j["project"] != id ||
		j["registered"] != true || j["indexed"] != true || j["attached"] != false {
		t.Errorf("%s", out)
	}
}

func TestUIStopJSON(t *testing.T) {
	stubHubProcesses(t, []procreg.Entry{{PID: 101, Command: "ui"}, {PID: 102, Command: "ui"}}, nil, func(pid int) error {
		if pid == 102 {
			return errors.New("operation not permitted")
		}
		return nil
	})
	out, err := runUICommand(t, t.TempDir(), "stop", "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var j struct {
		Stopped []int `json:"stopped"`
		Failed  []struct {
			PID   int    `json:"pid"`
			Error string `json:"error"`
		} `json:"failed"`
		Attached []string `json:"attached"`
	}
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("ui stop --json is not JSON: %v\n%s", err, out)
	}
	if len(j.Stopped) != 1 || j.Stopped[0] != 101 || len(j.Failed) != 1 || j.Failed[0].PID != 102 || j.Attached == nil {
		t.Errorf("%s", out)
	}
}

// A stopped hub's run entry and token file go with it.
func TestUIStopRemovesTheRunEntryAndTheToken(t *testing.T) {
	dir, err := procreg.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "424242.json")
	if err := os.WriteFile(entry, []byte(`{"pid":424242,"command":"ui"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeHubToken(424242, "secret"); err != nil {
		t.Fatal(err)
	}
	stubHubProcesses(t, []procreg.Entry{{PID: 424242, Command: "ui"}}, nil, func(int) error { return nil })
	if out, err := runUICommand(t, t.TempDir(), "stop"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(entry); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the run entry is still there: %v", err)
	}
	if readHubToken(424242) != "" {
		t.Error("the token file is still there")
	}
}

// ui stop asks the hub to stop (SIGTERM, which runs its graceful shutdown and
// removes its run entry) and kills it only when it does not.
func TestStopGracefullyAsksFirstThenKills(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM for another process on Windows")
	}
	start := func(script string) (*exec.Cmd, chan error) {
		// The script prints a line once its trap is set: a fixed sleep lost
		// that race on a loaded machine, and SIGTERM then killed the shell
		// before it could ignore it.
		c := exec.Command("sh", "-c", script)
		out, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
			t.Fatalf("the shell did not report its trap: %v", err)
		}
		done := make(chan error, 1)
		go func() { done <- c.Wait() }()
		return c, done
	}
	polite, done := start(`trap 'exit 0' TERM; echo ready; while :; do sleep 0.05; done`)
	if err := stopGracefully(polite.Process.Pid, 5*time.Second, func(int) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("a process that stops on SIGTERM ended with %v; it was not asked first", err)
	}

	stubborn, done := start(`trap '' TERM; echo ready; while :; do sleep 0.05; done`)
	if err := stopGracefully(stubborn.Process.Pid, 300*time.Millisecond, func(int) bool { return true }); err != nil {
		t.Fatal(err)
	}
	err := <-done
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Errorf("a process that ignores SIGTERM ended with %v; want SIGKILL after the wait", err)
	}
}

func TestHubTokenFileIsPrivate(t *testing.T) {
	parallelTest(t)
	if err := writeHubToken(31337, "tok"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeHubToken(31337) })
	if got := readHubToken(31337); got != "tok" {
		t.Fatalf("read %q", got)
	}
	p, err := hubTokenPath(31337)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("token file mode %v, want 0600", fi.Mode().Perm())
	}
}

// The hub's token reaches the page only through the URL `ui` prints; the
// health route no longer hands it out, and the printed URL's token works.
func TestUIPrintsALoginURLAndHealthKeepsTheTokenToItself(t *testing.T) {
	a, b := hubRepo(t, "hub-login-a"), hubRepo(t, "hub-login-b")
	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	defer cancel()
	buf := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- execUI(ctx, a, buf, "--foreground", "--port", "0", "--json") }()
	pageURL := waitForURL(t, buf)
	var started map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &started); err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	login, _ := started["login_url"].(string)
	lu, err := url.Parse(login)
	if err != nil || !strings.HasPrefix(login, pageURL) {
		t.Fatalf("login_url %q is not the page URL %q with a token", login, pageURL)
	}
	token := lu.Query().Get("hub_token")
	if len(token) < 32 {
		t.Fatalf("login_url %q carries no token", login)
	}
	pu, _ := url.Parse(pageURL)
	base := pu.Scheme + "://" + pu.Host

	health := getText(t, base+"/api/v1/hub")
	if strings.Contains(health, token) {
		t.Fatalf("the health route hands out the token: %s", health)
	}

	// The token from the URL works on a writing route.
	bID := registered(t, b, "hub-login-b")
	req, _ := http.NewRequest(http.MethodPost, base+"/api/v1/hub/projects/"+url.PathEscape(bID), nil)
	req.Header.Set(uihub.HubAuthHeader, token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("attach with the URL's token answered %d", res.StatusCode)
	}

	// A `ui` that joins the hub prints the same kind of URL.
	out, err := runUICommand(t, b, "--port", pu.Port(), "--json")
	if err != nil {
		t.Fatalf("join: %v\n%s", err, out)
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if jl, _ := j["login_url"].(string); !strings.Contains(jl, "hub_token="+token) {
		t.Errorf("join login_url = %q, want the hub's token", jl)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("hub exited with %v", err)
	}
	if readHubToken(os.Getpid()) != "" {
		t.Error("the hub left its token file behind")
	}
}

// The hub's cleanup stops a project's processes by root; a root recorded
// through a symlink (/tmp and /private/tmp on macOS) is the same project.
func TestStopProjectProcessesMatchesCanonicalRoots(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	was := projectProcesses
	projectProcesses = func() ([]procreg.Entry, error) {
		return []procreg.Entry{{PID: 9001, Command: "watch", Project: link}, {PID: 9002, Command: "watch", Project: t.TempDir()}}, nil
	}
	t.Cleanup(func() { projectProcesses = was })
	if got := stopProjectProcesses(real, true); len(got) != 1 || got[0] != 9001 {
		t.Errorf("matched %v, want the process recorded under the symlinked root", got)
	}
	if got := stopProjectProcesses(link+string(filepath.Separator), true); len(got) != 1 || got[0] != 9001 {
		t.Errorf("matched %v for the root written with a trailing separator", got)
	}
}

// The hub's builder opens a project like every server (card 14.17): an index
// SQLite cannot read is set aside, an empty one stands in its place and a
// rebuild is started, so the hub serves the project, its answers marked
// UNRELIABLE until the rebuild is done, instead of failing it.
func TestPortalRuntimeOnCorruptIndexSetsItAsideAndRebuilds(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	db := filepath.Join(root, IndexDir, IndexFile)
	for _, f := range []string{db + "-wal", db + "-shm"} {
		_ = os.Remove(f)
	}
	if err := os.WriteFile(db, bytes.Repeat([]byte("not a database "), 512), 0o600); err != nil {
		t.Fatal(err)
	}
	_, closeFn, err := portalRuntime(&Global{Quiet: true})(stdctx.Background(), uihub.Project{ID: "a", Path: root})
	if err != nil {
		t.Fatalf("the hub refused a project whose corrupt index should have been set aside: %v (%T)", err, err)
	}
	closeFn()
	// The answer cache's warm-up runs in the background and the close does
	// not wait for it; let the index directory settle before t.TempDir
	// removes it.
	t.Cleanup(func() { waitDirSettled(filepath.Dir(db), 5*time.Second) })
	if m, _ := filepath.Glob(db + ".damaged-*"); len(m) != 1 {
		t.Errorf("the corrupt index was not set aside: %v", m)
	}
	if store.ReadRebuilding(filepath.Dir(db)) == nil {
		t.Error("no rebuilding record, so answers would not say the index is being rebuilt")
	}
}

// waitDirSettled returns once the names under dir stop changing between two
// looks 200 ms apart, or after limit.
func waitDirSettled(dir string, limit time.Duration) {
	list := func() string {
		var names []string
		_ = filepath.Walk(dir, func(p string, _ os.FileInfo, _ error) error {
			names = append(names, p)
			return nil
		})
		return strings.Join(names, "\n")
	}
	prev := list()
	for end := time.Now().Add(limit); time.Now().Before(end); {
		time.Sleep(200 * time.Millisecond)
		cur := list()
		if cur == prev {
			return
		}
		prev = cur
	}
}

// The fixes printed for each project can be pasted into a shell as they are.
func TestPrintProjectsQuotesIDsInItsCommands(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	if err := printProjects(&buf, "/home/x", []uihub.Project{
		{ID: "my proj", Name: "my proj", Path: "/gone/my proj", Status: uihub.StatusPathMissing, Attached: true},
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "graphlume ui detach 'my proj'") {
		t.Errorf("unquoted ID in a command:\n%s", buf.String())
	}
}
