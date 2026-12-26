package uihub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/store"

	"github.com/sutrakam/graphlume/internal/pagekey"
)

type hubFixture struct {
	srv   *httptest.Server
	cat   Catalog
	ids   fixtureIDs
	f     *fakeBuilds
	rts   *Runtimes
	token string
}

// newHub serves a hub over the fixture's projects; each project's API echoes
// the path it was handed, so routing and prefix stripping are visible.
func newHub(t *testing.T) *hubFixture {
	t.Helper()
	cat, ids := fixture(t)
	f := newFakeBuilds()
	f.h = func(id string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/panic" {
				panic("boom")
			}
			_, _ = io.WriteString(w, id+" "+r.URL.Path)
		})
	}
	rts := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	live := NewLive(cat, rts.Retire)
	h := Handler(Options{Catalog: cat, Live: live, Runtimes: rts, HomeProject: ids.indexed, Version: "test", Token: "t0k3n",
		Addr: func() string { return "127.0.0.1:0" }})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &hubFixture{srv: srv, cat: cat, ids: ids, f: f, rts: rts, token: "t0k3n"}
}

// session is the cookie this hub sets for its token.
func (h *hubFixture) session() *http.Cookie {
	s := &server{Options: Options{Token: h.token}}
	return &http.Cookie{Name: SessionCookie, Value: s.sessionValue()}
}

func (h *hubFixture) do(t *testing.T, method, path string, hdr map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, h.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	// Reads carry the session a browser holds after login; writes and health
	// carry only what the test gives them, so their token checks stay visible.
	if method == http.MethodGet && path != "/api/v1/hub" {
		req.AddCookie(h.session())
		req.Header.Set(pagekey.Header, pageKeyOf(h.token))
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	if loc := res.Header.Get("Location"); loc != "" {
		return res.StatusCode, loc
	}
	return res.StatusCode, string(b)
}

func TestServerRoutesProjectAPIWithPrefixStripped(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil)
	if code != 200 || body != "alpha /api/v1/tools" {
		t.Fatalf("%d %q", code, body)
	}
}

func TestServerDetachedProjectIs404WithDetachedFlag(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.unindexed+"/api/v1", nil)
	var m map[string]any
	_ = json.Unmarshal([]byte(body), &m)
	if code != http.StatusNotFound || m["detached"] != true {
		t.Fatalf("%d %s", code, body)
	}
}

func TestServerServesThePageForAnyProjectPath(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	for _, p := range []string{"/p/" + h.ids.indexed + "/", "/p/whatever/"} {
		if code, body := h.do(t, http.MethodGet, p, nil); code != 200 || !strings.Contains(body, "<title>GraphLume") {
			t.Errorf("%s: %d", p, code)
		}
	}
	if code, loc := h.do(t, http.MethodGet, "/p/"+h.ids.indexed, nil); code != http.StatusMovedPermanently || loc != "/p/alpha/" {
		t.Errorf("no trailing slash: %d %s", code, loc)
	}
}

func TestServerHealthIdentifiesTheHub(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	_, body := h.do(t, http.MethodGet, "/api/v1/hub", nil)
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	if m["name"] != "GraphLume" || m["hub"] != true || m["home_project"] != "alpha" {
		t.Fatalf("%v", m)
	}
}

func TestServerAttachDetachNeedToken(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	// Make a second indexed project to attach: index beta.
	ps, _ := h.cat.Load()
	var beta Project
	for _, p := range ps {
		if p.ID == h.ids.unindexed {
			beta = p
		}
	}
	if err := writeFile(h.cat.IndexPath(beta.Path)); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/hub/projects/" + beta.ID
	if code, _ := h.do(t, http.MethodPost, path, nil); code != http.StatusForbidden {
		t.Fatalf("no token: %d", code)
	}
	if code, _ := h.do(t, http.MethodPost, path, map[string]string{HubAuthHeader: "wrong"}); code != http.StatusForbidden {
		t.Fatalf("wrong token: %d", code)
	}
	if code, body := h.do(t, http.MethodPost, path, map[string]string{HubAuthHeader: h.token}); code != 200 {
		t.Fatalf("attach: %d %s", code, body)
	}
	if st, _ := multirepo.LoadHubState(h.cat.Home); !st.IsAttached(beta.ID) {
		t.Fatal("attach did not reach hub.json")
	}
	if code, body := h.do(t, http.MethodGet, "/p/"+beta.ID+"/api/v1", nil); code != 200 || !strings.HasPrefix(body, "beta ") {
		t.Fatalf("attached project not served: %d %s", code, body)
	}
	if code, _ := h.do(t, http.MethodDelete, path, map[string]string{HubAuthHeader: h.token}); code != 200 {
		t.Fatalf("detach: %d", code)
	}
	if h.rts.Open(beta.ID) {
		t.Error("detach left the runtime open")
	}
	if code, _ := h.do(t, http.MethodGet, "/p/"+beta.ID+"/api/v1", nil); code != http.StatusNotFound {
		t.Errorf("detached project still served: %d", code)
	}
}

func TestServerRefusesAttachOfUnindexedProject(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	code, _ := h.do(t, http.MethodPost, "/api/v1/hub/projects/"+h.ids.unindexed, map[string]string{HubAuthHeader: h.token})
	if code != http.StatusConflict {
		t.Fatalf("%d, want 409", code)
	}
	if code, _ := h.do(t, http.MethodPost, "/api/v1/hub/projects/nope", map[string]string{HubAuthHeader: h.token}); code != http.StatusNotFound {
		t.Fatalf("unknown id: %d, want 404", code)
	}
}

func TestServerRefusesCrossOrigin(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	code, _ := h.do(t, http.MethodPost, "/api/v1/hub/projects/"+h.ids.indexed,
		map[string]string{HubAuthHeader: h.token, "Origin": "http://evil.example"})
	if code != http.StatusForbidden {
		t.Fatalf("%d, want 403", code)
	}
}

func TestServerRootRedirectsToAnAttachedProject(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	code, loc := h.do(t, http.MethodGet, "/", nil)
	if code != http.StatusSeeOther || loc != "/p/alpha/" {
		t.Fatalf("%d %s", code, loc)
	}
}

func TestServerLegacyAPIGoesToHomeProject(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	if code, body := h.do(t, http.MethodGet, "/api/v1/tools", nil); code != 200 || body != "alpha /api/v1/tools" {
		t.Fatalf("%d %q", code, body)
	}
}

func TestServerRecoversAProjectPanic(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	if code, _ := h.do(t, http.MethodGet, "/p/alpha/api/v1/panic", nil); code != http.StatusInternalServerError {
		t.Fatalf("%d, want 500", code)
	}
	if code, _ := h.do(t, http.MethodGet, "/p/alpha/api/v1/tools", nil); code != 200 {
		t.Fatalf("after a panic: %d", code)
	}
}

// The bodies below are plan 3's contract (docs/portal-architecture.md,
// "Outdated indexes"); the portal is built against them, so a key added,
// renamed or nested here breaks its banner.

// conflictBody reads a 409 and fails unless its keys are exactly want.
func conflictBody(t *testing.T, code int, body string, want ...string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("%d %s: %v", code, body, err)
	}
	if code != http.StatusConflict {
		t.Fatalf("status %d, want 409: %s", code, body)
	}
	got := slices.Sorted(maps.Keys(m))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("keys %v, want exactly %v: %s", got, want, body)
	}
	return m
}

// The audit saw 40 x 502 and uncaught page errors for a v1.1.0 index; one
// 409 naming the command is what the page needs.
func TestServerOutdatedIndexIs409SchemaOutdated(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	h.f.mu.Lock()
	h.f.fail[h.ids.indexed] = fmt.Errorf("open the index: %w", &store.ErrSchemaOutdated{Found: 5, Wanted: 6})
	h.f.mu.Unlock()

	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools/overview", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project", "schema")
	schema, _ := m["schema"].(map[string]any)
	if m["code"] != "schema_outdated" || m["fix"] != "graphlume migrate" || m["project"] != h.ids.indexed ||
		schema["have"] != float64(5) || schema["want"] != float64(6) || len(schema) != 2 {
		t.Fatalf("%s", body)
	}
	if msg, _ := m["error"].(string); !strings.Contains(msg, "graphlume migrate") {
		t.Errorf("error is not the message string: %v", m["error"])
	}

	// The legacy home-project route answers the same.
	code, body = h.do(t, http.MethodGet, "/api/v1/tools", nil)
	if conflictBody(t, code, body, "error", "code", "fix", "project", "schema")["code"] != "schema_outdated" {
		t.Fatalf("legacy route: %s", body)
	}

	// After 'graphlume migrate' the next request opens the project without a
	// hub restart: a failed build is not cached.
	h.f.mu.Lock()
	delete(h.f.fail, h.ids.indexed)
	h.f.mu.Unlock()
	if code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil); code != http.StatusOK {
		t.Fatalf("after migrate: %d %s", code, body)
	}
}

// An attached project whose index was deleted (Lookup re-reads the catalog
// on every request, so it is now "not indexed").
func TestServerMissingIndexIs409NoIndex(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	ps, err := h.cat.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.ID == h.ids.indexed {
			if err := os.Remove(testIndexPath(p.Path)); err != nil {
				t.Fatal(err)
			}
		}
	}
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project")
	if m["code"] != "no_index" || m["fix"] != "graphlume index" || m["project"] != h.ids.indexed {
		t.Fatalf("%s", body)
	}
}

func TestServerNewerIndexIs409SchemaNewer(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	h.f.mu.Lock()
	h.f.fail[h.ids.indexed] = &store.ErrSchemaNewer{Found: 9, Latest: 7}
	h.f.mu.Unlock()
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project", "schema")
	if schema, _ := m["schema"].(map[string]any); m["code"] != "schema_newer" || schema["have"] != float64(9) || schema["want"] != float64(7) {
		t.Fatalf("%s", body)
	}
}

// An index deleted while the hub already holds the project: the catalog's
// status is cached until the registry changes, so the request reaches the
// builder, which fails for want of a file. That is still no_index, not a 502
// (found checking the contract against a real hub, plan 4 Task 3 Step 6).
func TestServerIndexDeletedAfterLoadIs409NoIndex(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	if code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil); code != http.StatusOK {
		t.Fatalf("first request: %d %s", code, body)
	}
	ps, err := h.cat.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.ID == h.ids.indexed {
			if err := os.Remove(testIndexPath(p.Path)); err != nil {
				t.Fatal(err)
			}
		}
	}
	h.f.mu.Lock()
	h.f.fail[h.ids.indexed] = fmt.Errorf("no index at %s", "the deleted path")
	h.f.mu.Unlock()
	code, body := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/tools", nil)
	m := conflictBody(t, code, body, "error", "code", "fix", "project")
	if m["code"] != "no_index" || m["fix"] != "graphlume index" || m["project"] != h.ids.indexed {
		t.Fatalf("%s", body)
	}
}

func TestHubStopRequiresToken(t *testing.T) {
	t.Parallel()
	cat, ids := fixture(t)
	f := newFakeBuilds()
	rts := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	stopped := make(chan struct{}, 4)
	h := Handler(Options{Catalog: cat, Live: NewLive(cat, rts.Retire), Runtimes: rts, HomeProject: ids.indexed,
		Version: "9.9.9", Token: "t0k3n", Stop: func() { stopped <- struct{}{} }})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	post := func(hdr map[string]string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/hub/stop", nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if code := post(nil); code != http.StatusForbidden {
		t.Fatalf("no token: %d", code)
	}
	if code := post(map[string]string{HubAuthHeader: "wrong"}); code != http.StatusForbidden {
		t.Fatalf("wrong token: %d", code)
	}
	select {
	case <-stopped:
		t.Fatal("stop ran without the token")
	default:
	}
	if code := post(map[string]string{HubAuthHeader: "t0k3n"}); code != http.StatusAccepted {
		t.Fatalf("with token: %d", code)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not run with the token")
	}
	res, err := http.Get(srv.URL + "/api/v1/hub")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(res.Body).Decode(&m)
	if m["version"] != "9.9.9" || m["can_stop"] != true {
		t.Fatalf("health: %v", m)
	}
}

func TestServerHealthNamesTheOwner(t *testing.T) {
	t.Parallel()
	h := newHub(t)
	_, body := h.do(t, http.MethodGet, "/api/v1/hub", nil)
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	if m["owner"] != OwnerID() || OwnerID() == "" {
		t.Fatalf("owner = %v, want %q", m["owner"], OwnerID())
	}
}
