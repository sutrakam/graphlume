package uihub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/restapi"

	"github.com/sutrakam/graphlume/internal/pagekey"
)

func jsonBody(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not JSON: %v: %s", err, body)
	}
	return m
}

func (h *hubFixture) rootOf(t *testing.T, id string) string {
	t.Helper()
	ps, err := h.cat.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.ID == id {
			return p.Path
		}
	}
	t.Fatalf("no project %s", id)
	return ""
}

// A corrupt index is a state of the project the page can name a fix for, like
// no_index: a 409 with a code, never a bare 502.
func TestServerCorruptIndexIs409IndexCorrupt(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	h.f.mu.Lock()
	h.f.fail[h.ids.indexed] = fmt.Errorf("open: %w", &IndexCorruptError{Err: errors.New("the index at x is corrupt (file is not a database (26))")})
	h.f.mu.Unlock()
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project")
	if m["code"] != "index_corrupt" || m["fix"] != "graphlume init && graphlume index" || m["project"] != h.ids.indexed {
		t.Fatalf("%s", body)
	}
}

// Any other failure to open an index is the hub's own: a 500 with a code,
// not a 502 (the hub is not a gateway).
func TestServerOpenFailureIs500WithACode(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	h.f.mu.Lock()
	h.f.fail[h.ids.indexed] = errors.New("too many open files")
	h.f.mu.Unlock()
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil)
	m := jsonBody(t, body)
	if code != http.StatusInternalServerError || m["code"] != "index_open_failed" || m["project"] != h.ids.indexed {
		t.Fatalf("%d %s", code, body)
	}
}

// A project whose directory was moved or deleted after the hub read it is
// not "no index; run graphlume index in <a directory that is gone>".
func TestServerMovedProjectIsPathMissing(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	if code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil); code != http.StatusOK {
		t.Fatalf("first request: %d %s", code, body)
	}
	root := h.rootOf(t, h.ids.indexed)
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	h.f.mu.Lock()
	h.f.fail[h.ids.indexed] = errors.New("no such file or directory")
	h.f.mu.Unlock()
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project")
	if m["code"] != "path_missing" || m["fix"] != "graphlume ui detach alpha" {
		t.Fatalf("%s", body)
	}
	if msg, _ := m["error"].(string); strings.Contains(msg, "graphlume index") || !strings.Contains(msg, root) {
		t.Errorf("message %q should name the missing directory and not ask for an index there", msg)
	}
}

// The same when the hub first reads the project with its directory gone.
func TestServerAttachedProjectWithNoDirectoryIsPathMissing(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	if err := multirepo.MutateHubState(context.Background(), h.cat.Home, func(s *multirepo.HubState) error {
		s.Attach(h.ids.gone)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.gone+"/api/v1/tools", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project")
	if m["code"] != "path_missing" || m["fix"] != "graphlume ui detach gamma" {
		t.Fatalf("%s", body)
	}
}

// The attach command is offered only for a registered project, and quoted so
// it can be pasted into a shell as it is.
func TestServerAttachHintIsQuotedAndOnlyForRegisteredProjects(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	root := filepath.Join(t.TempDir(), "my proj")
	if err := os.MkdirAll(filepath.Join(root, ".graphlume"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(testIndexPath(root)); err != nil {
		t.Fatal(err)
	}
	if err := multirepo.RegisterProject(context.Background(), h.cat.Home, multirepo.ProjectEntry{Name: "my proj", RootPath: root}); err != nil {
		t.Fatal(err)
	}
	code, body := h.do(t, http.MethodGet, "/p/my%20proj/api/v1/tools", nil)
	m := jsonBody(t, body)
	if code != http.StatusNotFound || m["detached"] != true || m["registered"] != true || m["attach"] != "graphlume ui attach 'my proj'" {
		t.Fatalf("%d %s", code, body)
	}
	code, body = h.do(t, http.MethodGet, "/p/nope/api/v1/tools", nil)
	m = jsonBody(t, body)
	if code != http.StatusNotFound || m["registered"] != false || m["code"] != "unknown_project" {
		t.Fatalf("%d %s", code, body)
	}
	if _, ok := m["attach"]; ok {
		t.Errorf("an attach command was offered for an ID nobody registered: %s", body)
	}
}

func TestShellQuote(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"alpha":            "alpha",
		"repo-1a2b3c4d":    "repo-1a2b3c4d",
		"my proj":          "'my proj'",
		"it's":             `'it'\''s'`,
		"$(rm -rf x)":      "'$(rm -rf x)'",
		"":                 "''",
		"a;b":              "'a;b'",
		"name.with_dots@1": "name.with_dots@1",
	} {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

// The token that guards the writing routes is not handed to whoever asks
// the unauthenticated health route: any local process could read it there.
func TestServerHealthDoesNotRevealTheToken(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	_, body := h.do(t, http.MethodGet, "/api/v1/hub", nil)
	if strings.Contains(body, h.token) {
		t.Fatalf("the health answer carries the hub token: %s", body)
	}
	m := jsonBody(t, body)
	if _, ok := m["token"]; ok {
		t.Fatalf("the health answer has a token field: %s", body)
	}
	if m["authorised"] != false {
		t.Errorf("authorised without the token: %s", body)
	}
	_, body = h.do(t, http.MethodGet, "/api/v1/hub", map[string]string{HubAuthHeader: h.token})
	if jsonBody(t, body)["authorised"] != true {
		t.Errorf("not authorised with the token: %s", body)
	}
}

// A project handler that panics after it began its answer: the hub cannot
// send a JSON error any more, and appending one corrupts the body. It aborts
// the response instead.
func TestServerPanicAfterTheAnswerStartedAbortsIt(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	h.f.mu.Lock()
	h.f.h = func(string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"partial":`)
			panic("boom")
		})
	}
	h.f.mu.Unlock()
	req, err := http.NewRequest(http.MethodGet, h.srv.URL+"/p/"+h.ids.indexed+"/api/v1/tools", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(h.session())
	req.Header.Set(pagekey.Header, pageKeyOf(h.token))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return // the connection was aborted before any answer: also right
	}
	defer func() { _ = res.Body.Close() }()
	b, rerr := io.ReadAll(res.Body)
	if strings.Contains(string(b), `"error"`) {
		t.Fatalf("an error was appended to a started answer: %q", b)
	}
	if rerr == nil {
		t.Errorf("the started answer ended cleanly (%q); it must be aborted so the client sees it failed", b)
	}
}

// A project's API index, served through /p/<id>/, links to that project's
// API and not to the home project's /api/v1.
func TestServerProjectAPILinksStayUnderTheProject(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	h.f.mu.Lock()
	h.f.h = func(string) http.Handler {
		return restapi.Handler(nil, restapi.Info{Project: "x"})
	}
	h.f.mu.Unlock()
	_, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1", nil)
	var idx struct {
		Links map[string]string `json:"links"`
	}
	if err := json.Unmarshal([]byte(body), &idx); err != nil {
		t.Fatal(err)
	}
	if idx.Links["tools"] != "/p/alpha/api/v1/tools" {
		t.Errorf("links = %v", idx.Links)
	}
}
