package uihub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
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

func (h *hubFixture) do(t *testing.T, method, path string, hdr map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, h.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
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
	if m["name"] != "GraphLume" || m["hub"] != true || m["token"] != h.token || m["home_project"] != "alpha" {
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
