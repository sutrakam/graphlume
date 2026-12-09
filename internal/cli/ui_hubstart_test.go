package cli

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
	"github.com/satyendrakumarsingh/graphlume/internal/uihub"
)

// hubAnswering serves /api/v1/hub as a hub would and returns its address.
func hubAnswering(t *testing.T, info map[string]any) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/hub" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(info)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

// Anything on the port can answer the unauthenticated probe. It once chose
// the address `ui` printed and, by naming a real hub's pid, was handed that
// hub's token in the URL.
func TestProbedHubGetsNeitherItsOwnAddressNorAnotherHubsToken(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	// The real hub: this process, registered at its own address, with a token.
	realHub := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "pid": os.Getpid()})
	done, err := procreg.Register(procreg.Entry{Command: "ui", Addr: realHub, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if err := writeHubToken(os.Getpid(), "real-token"); err != nil {
		t.Fatal(err)
	}
	defer removeHubToken(os.Getpid())

	// A squatter on another port claims the real hub's pid and points away.
	squatter := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "pid": os.Getpid(), "address": "evil.example:80"})
	info, res := probeHub(squatter)
	if res != probeIsHub {
		t.Fatalf("probe = %v", res)
	}
	if info.Address != squatter {
		t.Errorf("address %q; want the probed %q, never the one the answer names", info.Address, squatter)
	}
	if tok := hubTokenFor(info); tok != "" {
		t.Errorf("a hub at %s that procreg does not list there was given the token %q", squatter, tok)
	}

	// The real hub, probed where procreg lists it, gets its token.
	info, _ = probeHub(realHub)
	if tok := hubTokenFor(info); tok != "real-token" {
		t.Errorf("the registered hub's token = %q, want real-token", tok)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func portOf(t *testing.T, addr string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(p)
	return n
}

func lastDetachedStart(t *testing.T) []string {
	t.Helper()
	detachedStarts.Lock()
	defer detachedStarts.Unlock()
	if len(detachedStarts.cmds) == 0 {
		t.Fatal("nothing was started detached")
	}
	return detachedStarts.cmds[len(detachedStarts.cmds)-1]
}

func TestSpawnHubStartsTheHubDetachedAndJoinsItOnItsPort(t *testing.T) {
	home := t.TempDir()
	addr := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "version": "test", "pid": 4242})
	g := testGlobal(t, t.TempDir())

	info, err := spawnHub(g, home, uiOptions{Host: "127.0.0.1", Port: portOf(t, addr)})
	if err != nil {
		t.Fatalf("spawnHub: %v", err)
	}
	if info.PID != 4242 || info.Address != addr {
		t.Errorf("joined %+v; want pid 4242 at %s", info, addr)
	}
	want := []string{"ui", "--foreground", "--port", strconv.Itoa(portOf(t, addr)), "--host", "127.0.0.1", "--project", g.Config().RepoRoot}
	if got := lastDetachedStart(t); !slices.Equal(got[1:], want) {
		t.Errorf("started %v; want <self> %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(home, multirepo.GlobalRegistryDir, "hub.log")); err != nil {
		t.Errorf("the hub's output has no log file: %v", err)
	}
}

func TestSpawnHubOnAnyPortFindsTheHubThroughProcreg(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	addr := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "pid": 5151})
	done, err := procreg.Register(procreg.Entry{Command: "ui", Addr: addr, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	info, err := spawnHub(testGlobal(t, t.TempDir()), t.TempDir(), uiOptions{Host: "127.0.0.1", Port: 0})
	if err != nil || info.PID != 5151 {
		t.Fatalf("spawnHub on port 0 = %+v, %v; want the hub procreg names", info, err)
	}
}

func TestSpawnHubSaysWhereTheLogIsWhenNothingAnswers(t *testing.T) {
	was := hubStartWait
	hubStartWait = 300 * time.Millisecond
	t.Cleanup(func() { hubStartWait = was })
	home := t.TempDir()
	_, err := spawnHub(testGlobal(t, t.TempDir()), home, uiOptions{Host: "127.0.0.1", Port: freePort(t)})
	if err == nil || !strings.Contains(err.Error(), "did not answer within 300ms") ||
		!strings.Contains(err.Error(), filepath.Join(home, multirepo.GlobalRegistryDir, "hub.log")) {
		t.Errorf("err = %v; want the wait and the log's path", err)
	}
}

func TestFindHubTellsAHubFromAForeignServerAndAFreePort(t *testing.T) {
	hub := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true})
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>not a hub</html>"))
	}))
	t.Cleanup(foreign.Close)
	for _, tc := range []struct {
		name string
		port int
		want probeResult
	}{
		{"hub", portOf(t, hub), probeIsHub},
		{"foreign", portOf(t, foreign.Listener.Addr().String()), probeForeign},
		{"free", freePort(t), probeFree},
	} {
		if _, got, _ := findHub("127.0.0.1", tc.port); got != tc.want {
			t.Errorf("%s: findHub = %v, want %v", tc.name, got, tc.want)
		}
	}

	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	if _, res, addr := findHub("127.0.0.1", 0); res != probeFree || addr != "" {
		t.Errorf("port 0 with nothing recorded = %v %q; want free", res, addr)
	}
	done, err := procreg.Register(procreg.Entry{Command: "ui", Addr: hub, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if _, res, addr := findHub("127.0.0.1", 0); res != probeIsHub || addr != hub {
		t.Errorf("port 0 with a recorded hub = %v %q; want %s", res, addr, hub)
	}
}

func TestPrintProjectsListsEveryProjectAndTheFixForEachProblem(t *testing.T) {
	parallelTest(t)
	var out bytes.Buffer
	now := time.Now().UTC()
	if err := printProjects(&out, "/home/dev", []uihub.Project{
		{ID: "pay", Name: "payments", Path: "/home/dev/src/pay", Status: uihub.StatusIndexed, Attached: true,
			LastIndexedAt: now.Add(-3*time.Hour - time.Minute).Format(time.RFC3339), Languages: []string{"go", "typescript"}},
		{ID: "web", Name: "web", Path: "/srv/web", Status: uihub.StatusNotIndexed},
		{ID: "gone", Name: "gone", Path: "/home/dev/gone", Status: uihub.StatusPathMissing, Attached: true},
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ID", "pay", "attached", "3h ago", "go, typescript", "~/src/pay",
		"available", "/srv/web",
		"web: run 'graphlume index' in /srv/web",
		"gone: its directory is gone; 'graphlume ui detach gone'",
		"Attach: graphlume ui attach <id>",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the list lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	if err := printProjects(&out, "/home/dev", nil); err != nil || !strings.Contains(out.String(), "No projects. Run 'graphlume init'") {
		t.Errorf("an empty registry: %v\n%s", err, out.String())
	}
}

func TestHumanAgeReadsLikeAPerson(t *testing.T) {
	parallelTest(t)
	now := time.Now()
	for ts, want := range map[string]string{
		now.Add(-20 * time.Second).Format(time.RFC3339):               "just now",
		now.Add(-5*time.Minute - 10*time.Second).Format(time.RFC3339): "5m ago",
		now.Add(-3*time.Hour - time.Minute).Format(time.RFC3339):      "3h ago",
		now.Add(-72*time.Hour - time.Minute).Format(time.RFC3339):     "3d ago",
		"yesterday": "—",
		"":          "—",
	} {
		if got := humanAge(ts); got != want {
			t.Errorf("humanAge(%q) = %q, want %q", ts, got, want)
		}
	}
}

// A hub left running from before an upgrade serves the old build's pages and
// answers: `ui` stops it and starts one of this build, naming both versions,
// instead of printing a command for the person to run.
func TestUIRestartsOlderHub(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	was := Version
	Version = "v1.2.0"
	t.Cleanup(func() { Version = was })
	proj := hubRepo(t, "hub-older")
	addr := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "version": "v1.1.0", "pid": 4242})
	signalled := stubHubProcesses(t, []procreg.Entry{{PID: 4242, Command: "ui", Addr: addr, Version: "v1.1.0"}}, nil,
		func(int) error { return nil })
	before := detachedCount()

	out, err := runUICommand(t, proj, "--port", strconv.Itoa(portOf(t, addr)))
	if err != nil {
		t.Fatalf("ui: %v\n%s", err, out)
	}
	if !slices.Equal(*signalled, []int{4242}) {
		t.Errorf("signalled %v; want the older hub 4242", *signalled)
	}
	if got := detachedCount() - before; got != 1 {
		t.Errorf("%d hubs started; want one of this build", got)
	}
	if !strings.Contains(out, "v1.1.0") || !strings.Contains(out, "v1.2.0") || strings.Contains(out, "ui stop &&") {
		t.Errorf("the restart is not reported by version:\n%s", out)
	}

	// The same version, a newer hub and a version that is not a release are left alone.
	for _, v := range []string{"v1.2.0", "v1.3.0", "dev", ""} {
		a := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "version": v, "pid": 4243})
		*signalled = nil
		if _, err := runUICommand(t, proj, "--port", strconv.Itoa(portOf(t, a))); err != nil {
			t.Fatal(err)
		}
		if len(*signalled) != 0 {
			t.Errorf("a hub at %q was stopped", v)
		}
	}

	// An older hub the registry does not vouch for (another pid, or another
	// address) is left running and joined.
	for name, e := range map[string]procreg.Entry{
		"pid not listed":  {PID: 9999, Command: "ui", Version: "v1.1.0"},
		"address differs": {PID: 4244, Command: "ui", Addr: "127.0.0.1:1", Version: "v1.1.0"},
		"not a portal":    {PID: 4244, Command: "serve", Version: "v1.1.0"},
	} {
		a := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "version": "v1.1.0", "pid": 4244})
		if e.Addr == "" {
			e.Addr = a
		}
		signalled := stubHubProcesses(t, []procreg.Entry{e}, nil, func(int) error { return nil })
		before := detachedCount()
		if _, err := runUICommand(t, proj, "--port", strconv.Itoa(portOf(t, a))); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(*signalled) != 0 || detachedCount() != before {
			t.Errorf("%s: the hub was stopped or replaced (signalled %v)", name, *signalled)
		}
	}
}

func TestUIDoesNotJoinOtherUsersHub(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	other := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "pid": 4300, "owner": "not-this-user"})
	mine := hubAnswering(t, map[string]any{"name": "GraphLume", "hub": true, "pid": 4301, "owner": uihub.OwnerID()})

	if _, res := probeHub(other); res != probeOtherOwner {
		t.Errorf("a hub of another user: probe = %v, want probeOtherOwner", res)
	}
	if _, res := probeHub(mine); res != probeIsHub {
		t.Errorf("this user's hub: probe = %v, want probeIsHub", res)
	}

	// Port 0 skips a recorded hub of another user.
	done, err := procreg.Register(procreg.Entry{Command: "ui", Addr: other, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if _, res, _ := findHub("127.0.0.1", 0); res == probeIsHub {
		t.Error("findHub on any port joined another user's hub")
	}

	// A named port held by another user's hub: ui starts its own hub on a free port.
	was := hubStartWait
	hubStartWait = 300 * time.Millisecond
	t.Cleanup(func() { hubStartWait = was })
	g := testGlobal(t, t.TempDir())
	if _, err := spawnHub(g, t.TempDir(), uiOptions{Host: "127.0.0.1", Port: 0}); err == nil {
		t.Error("spawnHub on any port joined another user's hub")
	}
	if got := hubPortAfterOtherOwner(uiOptions{Host: "127.0.0.1", Port: portOf(t, other)}); got != 0 {
		t.Errorf("port after another user's hub = %d, want 0 (next free port)", got)
	}
}
