package uihub

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// studioHub is a hub whose project runtime answers every path with the path it
// was given, so a test sees what the hub forwards.
func studioHub(t *testing.T) (*httptest.Server, fixtureIDs) {
	t.Helper()
	cat, ids := fixture(t)
	f := newFakeBuilds()
	f.h = func(string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "saw "+r.URL.Path) })
	}
	rts := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	srv := httptest.NewServer(Handler(Options{Catalog: cat, Live: NewLive(cat, rts.Retire), Runtimes: rts,
		HomeProject: ids.indexed, Version: "test", Token: "t0k3n", Addr: func() string { return "127.0.0.1:0" }}))
	t.Cleanup(srv.Close)
	return srv, ids
}

func studioGet(t *testing.T, srv *httptest.Server, path string, hdr map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestStudioUnderHubRequiresSession(t *testing.T) {
	srv, ids := studioHub(t)
	base := "/p/" + ids.indexed + "/studio/"

	// No session: refused, and the project's runtime is never asked.
	if code, body := studioGet(t, srv, base, nil); code != http.StatusUnauthorized || !strings.Contains(body, "hub_login") {
		t.Fatalf("without a session: %d %s", code, body)
	}
	// The hub token, as a script sends it: the runtime sees the path below /p/<id>.
	auth := map[string]string{HubAuthHeader: "t0k3n"}
	if code, body := studioGet(t, srv, base+"api/v1/studio/capabilities", auth); code != http.StatusOK || body != "saw /studio/api/v1/studio/capabilities" {
		t.Fatalf("with the token: %d %q", code, body)
	}
	// The session cookie works the same.
	if code, _ := studioGet(t, srv, base, map[string]string{"Cookie": SessionCookie + "=" + (&server{Options: Options{Token: "t0k3n"}}).sessionValue()}); code != http.StatusOK {
		t.Fatalf("with the cookie: %d", code)
	}
	// No trailing slash: sent to the slash form.
	if code, _ := studioGet(t, srv, "/p/"+ids.indexed+"/studio", nil); code != http.StatusMovedPermanently {
		t.Fatalf("no slash: %d", code)
	}
	// The project's error answers hold for Studio: a detached project is the
	// same 404 body the API gives.
	code, body := studioGet(t, srv, "/p/"+ids.unindexed+"/studio/", auth)
	if code != http.StatusNotFound || !strings.Contains(body, `"detached"`) {
		t.Fatalf("detached: %d %s", code, body)
	}
}
