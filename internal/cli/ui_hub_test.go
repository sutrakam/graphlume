package cli

import (
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/internal/uihub"
)

// hubRepo is a directory named name holding a committed (empty) index.
// The tests that run `ui` take their own HOME (isolateHome) and so run
// serially. A hub, and every `ui` subcommand that lists projects, opens the
// index of each project the registry under HOME names; the parallel tests
// share one HOME, so a hub there opened other tests' indexes (setup's, the
// tool-call tests') while their temporary directories were being removed.
func hubRepo(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	seedIndex(t, dir)
	return dir
}

func registered(t *testing.T, root, name string) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := multirepo.RegisterProject(stdctx.Background(), home, multirepo.ProjectEntry{Name: name, RootPath: root}); err != nil {
		t.Fatal(err)
	}
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := multirepo.FindProjectByPath(reg, root)
	if !ok {
		t.Fatalf("%s not registered", root)
	}
	return p.ID
}

func attachedIDs(t *testing.T) *multirepo.HubState {
	t.Helper()
	home, _ := os.UserHomeDir()
	st, err := multirepo.LoadHubState(home)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// A second `ui`, in another repository, joins the running hub instead of
// failing on the port, and that repository is served through it.
func TestUIJoinsARunningHub(t *testing.T) {
	isolateHome(t)
	a, b := hubRepo(t, "hub-join-a"), hubRepo(t, "hub-join-b")

	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	defer cancel()
	buf := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- execUI(ctx, a, buf, "--foreground", "--port", "0", "--json") }()
	hubURL := waitForURL(t, buf)
	if !strings.Contains(hubURL, "/p/") {
		t.Fatalf("hub URL %q does not name the project", hubURL)
	}
	u, err := url.Parse(hubURL)
	if err != nil {
		t.Fatal(err)
	}

	out, err := runUICommand(t, b, "--port", u.Port(), "--json")
	if err != nil {
		t.Fatalf("join: %v\n%s", err, out)
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("join output %q: %v", out, err)
	}
	if j["joined"] != true {
		t.Fatalf("did not join the running hub: %s", out)
	}
	joined, _ := j["url"].(string)
	// The hub's own startup line carries its token.
	token := loginToken(t, buf.String())
	var idx map[string]any
	getJSON(t, joined+"api/v1", &idx, token)
	if idx["project"] != filepath.Base(b) {
		t.Errorf("served %v through the hub, want %s", idx["project"], filepath.Base(b))
	}
	// The first project is still served by the same hub.
	getJSON(t, hubURL+"api/v1", &idx, token)
	if idx["project"] != filepath.Base(a) {
		t.Errorf("served %v, want %s", idx["project"], filepath.Base(a))
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("hub exited with %v", err)
	}
}

func TestUIPrintURLNamesTheProjectPath(t *testing.T) {
	isolateHome(t)
	dir := hubRepo(t, "hub-print")
	id := registered(t, dir, "hub-print")
	out, err := runUICommand(t, dir, "--port", "7788", "--print-url")
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(out, "\n") // a note on stderr may follow
	if want := "http://127.0.0.1:7788/p/" + id + "/"; first != want {
		t.Errorf("--print-url = %q, want %q", first, want)
	}
}

func TestUIProjectsAttachDetach(t *testing.T) {
	isolateHome(t)
	repo := hubRepo(t, "hub-attach")
	id := registered(t, repo, "hub-attach")
	elsewhere := t.TempDir()

	out, err := runUICommand(t, elsewhere, "projects", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Projects []struct {
			ID, Status string
			Attached   bool
		}
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	found := false
	for _, p := range list.Projects {
		if p.ID == id {
			found = true
			if p.Status != "indexed" {
				t.Errorf("status %q, want indexed", p.Status)
			}
		}
	}
	if !found {
		t.Fatalf("projects does not list %s: %s", id, out)
	}

	if out, err := runUICommand(t, elsewhere, "attach", repo); err != nil {
		t.Fatalf("attach by path: %v\n%s", err, out)
	}
	if !attachedIDs(t).IsAttached(id) {
		t.Fatal("attach did not reach hub.json")
	}
	if out, err := runUICommand(t, elsewhere, "detach", id); err != nil {
		t.Fatalf("detach by id: %v\n%s", err, out)
	}
	if attachedIDs(t).IsAttached(id) {
		t.Fatal("detach did not reach hub.json")
	}
	if _, err := runUICommand(t, elsewhere, "detach", id); err == nil || !strings.Contains(err.Error(), "not attached") {
		t.Errorf("detach of a detached project: %v", err)
	}
}

func TestUIAttachRefusesAnUnindexedProject(t *testing.T) {
	isolateHome(t)
	dir := filepath.Join(t.TempDir(), "hub-unindexed")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	id := registered(t, dir, "hub-unindexed")
	_, err := runUICommand(t, t.TempDir(), "attach", id)
	if err == nil || !strings.Contains(err.Error(), "graphlume index") {
		t.Fatalf("err = %v, want the fix named", err)
	}
	if attachedIDs(t).IsAttached(id) {
		t.Error("an unindexed project was attached")
	}
}

// A name is repository content: two projects may share it, and then the
// command lists their IDs instead of picking one.
func TestUIAttachAmbiguousNameListsIDs(t *testing.T) {
	isolateHome(t)
	a := registered(t, hubRepo(t, "hub-amb-1"), "hub-shared-name")
	b := registered(t, hubRepo(t, "hub-amb-2"), "hub-shared-name")
	_, err := runUICommand(t, t.TempDir(), "attach", "hub-shared-name")
	if err == nil || !strings.Contains(err.Error(), a) || !strings.Contains(err.Error(), b) {
		t.Fatalf("err = %v, want both IDs", err)
	}
}

// Without a terminal, attach with no argument lists and fails instead of
// waiting for input that cannot come.
func TestUIAttachWithoutArgumentOrTerminalFails(t *testing.T) {
	isolateHome(t)
	registered(t, hubRepo(t, "hub-noarg"), "hub-noarg")
	out, err := runUICommand(t, t.TempDir(), "attach")
	if err == nil {
		t.Fatalf("attach with no argument succeeded: %s", out)
	}
}

// TestPortalRuntimeOnOutdatedIndexReturnsTheSchemaError pins that the hub's
// real builder keeps the store's error type, so the hub can answer its 409
// schema_outdated instead of a 502 (audit C-5).
func TestPortalRuntimeOnOutdatedIndexReturnsTheSchemaError(t *testing.T) {
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	shipNextMigration(t)
	_, closeFn, err := portalRuntime(&Global{Quiet: true})(stdctx.Background(), uihub.Project{ID: "a", Path: root})
	if err == nil {
		closeFn()
		t.Fatal("the hub opened an outdated index")
	}
	var outdated *store.ErrSchemaOutdated
	if !errors.As(err, &outdated) {
		t.Fatalf("error %v (%T) does not unwrap to store.ErrSchemaOutdated; the hub would answer 502", err, err)
	}
}

// W-15: a hub serving on a non-default port answered, and attach said "No hub
// is running". The configured port is the first place to look, not the only.
func TestUIAttachFindsAHubOnAnyPort(t *testing.T) {
	a, b := hubRepo(t, "hub-anyport-a"), hubRepo(t, "hub-anyport-b")
	registered(t, b, "hub-anyport-b")
	t.Setenv("GRAPHLUME_UI_PORT", "1") // nothing answers on the configured port

	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	defer cancel()
	buf := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- execUI(ctx, a, buf, "--foreground", "--port", "0", "--json") }()
	u, err := url.Parse(waitForURL(t, buf))
	if err != nil {
		t.Fatal(err)
	}

	out, err := runUICommand(t, t.TempDir(), "attach", b, "--json")
	if err != nil {
		t.Fatalf("attach: %v\n%s", err, out)
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	if got, _ := j["url"].(string); !strings.Contains(got, ":"+u.Port()+"/") {
		t.Errorf("attach url = %q, want the hub on port %s", got, u.Port())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("hub exited with %v", err)
	}
}

func TestHubLogRotatedNotTruncated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.log")
	for i, body := range []string{"run one", "run two", "run three", "run four", "run five"} {
		f, err := openHubLog(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(body); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		got, _ := os.ReadFile(path)
		if string(got) != body {
			t.Fatalf("run %d: hub.log = %q, want only this run's output", i, got)
		}
	}
	for n, want := range map[int]string{1: "run four", 2: "run three", 3: "run two"} {
		got, err := os.ReadFile(fmt.Sprintf("%s.%d", path, n))
		if err != nil || string(got) != want {
			t.Errorf("hub.log.%d = %q, %v; want %q", n, got, err, want)
		}
	}
	if _, err := os.Stat(path + ".4"); err == nil {
		t.Error("more than 3 backups kept")
	}
}

// The portal runtime opens the index the registry recorded, not the default
// location under the root.
func TestPortalRuntimeOpensTheRecordedDBPath(t *testing.T) {
	root := isolate(t)
	custom := filepath.Join(t.TempDir(), "moved", "index.db")
	pg, err := projectGlobalDB(&Global{Quiet: true}, root, custom)
	if err != nil {
		t.Fatal(err)
	}
	if pg.DBPath() != custom {
		t.Fatalf("DBPath = %q, want %q", pg.DBPath(), custom)
	}
	def, err := projectGlobalDB(&Global{Quiet: true}, root, "")
	if err != nil || def.DBPath() == custom {
		t.Fatalf("empty DBPath must keep the default: %v %q", err, def.DBPath())
	}
	_, closeFn, err := portalRuntime(&Global{Quiet: true})(stdctx.Background(), uihub.Project{ID: "a", Path: root, DBPath: custom})
	if err == nil {
		closeFn()
		t.Fatal("the runtime opened without an index at the recorded path")
	}
	if !strings.Contains(err.Error(), custom) {
		t.Errorf("error %q does not name the recorded path %s", err, custom)
	}
}
