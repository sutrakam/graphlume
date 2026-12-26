package uihub

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/pagekey"
	"github.com/sutrakam/graphlume/internal/pagekey/pagekeytest"
)

// newTestHubIn serves a hub over the fixture's projects with token as its
// hub token and dir as the directory its one-time login codes are read from.
func newTestHubIn(t *testing.T, token, dir string) http.Handler {
	t.Helper()
	cat, ids := fixture(t)
	f := newFakeBuilds()
	f.h = func(id string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, id+" "+r.URL.Path) })
	}
	rts := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	return Handler(Options{Catalog: cat, Live: NewLive(cat, rts.Retire), Runtimes: rts, HomeProject: ids.indexed,
		Version: "test", Token: token, LoginDir: dir, Addr: func() string { return "127.0.0.1:0" }})
}

func newTestHub(t *testing.T, token string) http.Handler {
	t.Helper()
	return newTestHubIn(t, token, t.TempDir())
}

func get(h http.Handler, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7777"+target, nil)
	req.RemoteAddr = "127.0.0.1:50000" // the hub refuses connections from other machines
	for _, c := range cookies {
		req.AddCookie(c)
		req.Header.Set(pagekey.Header, pageKeyOf("tok"))
	}
	h.ServeHTTP(rr, req)
	return rr
}

// pageKeyOf is the page key of a hub with this token.
func pageKeyOf(token string) string {
	return (&server{Options: Options{Token: token}}).derived(pageLabel)
}

// TestTheSessionCookieAloneReadsNothing: a browser sends the cookie to every
// port of the machine, so another user's listener can collect it.
func TestTheSessionCookieAloneReadsNothing(t *testing.T) {
	t.Parallel()
	h := newTestHub(t, "tok")
	login := get(h, "/p/alpha/?hub_token=tok")
	c := login.Result().Cookies()
	_, key := pagekeytest.Parse(login)
	if len(c) != 1 || key == "" || key == c[0].Value || strings.Contains(login.Header().Get("Set-Cookie"), key) {
		t.Fatalf("login: cookies %v, key %q: want both, apart", c, key)
	}
	do := func(method, target, key string) int {
		req := httptest.NewRequest(method, "http://127.0.0.1:7777"+target, strings.NewReader("{}"))
		req.RemoteAddr = "127.0.0.1:50000"
		req.AddCookie(c[0])
		if key != "" {
			req.Header.Set(pagekey.Header, key)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code
	}
	for _, r := range [][2]string{
		{"GET", "/api/v1"}, {"GET", "/api/v1/tools"}, {"GET", "/api/v1/hub/projects"}, {"GET", "/api/v1/hub/clean"},
		{"GET", "/p/alpha/api/v1"}, {"GET", "/p/alpha/api/v1/source?path=a"}, {"GET", "/p/alpha/api/v1/revision"},
		{"GET", "/p/alpha/api/v1/events"}, {"GET", "/p/alpha/api/v1/tools?page_key=" + key},
		{"POST", "/p/alpha/api/v1/tools/search"}, {"GET", "/p/alpha/%61pi/v1/tools"},
		{"GET", "/p/alpha/studio/api/v1/tools"}, {"POST", "/api/v1/hub/stop"},
		{"POST", "/api/v1/hub/projects/alpha"},
	} {
		if code := do(r[0], r[1], ""); code != http.StatusUnauthorized && code != http.StatusForbidden {
			t.Errorf("%s %s with the cookie alone: %d, want a refusal", r[0], r[1], code)
		}
		if code := do(r[0], r[1], strings.Repeat("0", len(key))); code != http.StatusUnauthorized && code != http.StatusForbidden {
			t.Errorf("%s %s with a wrong key: %d, want a refusal", r[0], r[1], code)
		}
	}
	for _, target := range []string{"/p/alpha/api/v1/tools", "/p/alpha/studio/api/v1/tools", "/api/v1/hub/projects"} {
		if code := do("GET", target, key); code != http.StatusOK {
			t.Errorf("%s with the cookie and the key: %d", target, code)
		}
	}
	// The pages and their files need no key: no script runs before they load.
	for _, target := range []string{"/p/alpha/", "/p/alpha/studio/", "/p/alpha/studio/app.js"} {
		if code := do("GET", target, ""); code != http.StatusOK {
			t.Errorf("%s: %d", target, code)
		}
	}
}

func TestHubReadsNeedSession(t *testing.T) {
	t.Parallel()
	h := newTestHub(t, "tok")
	for _, path := range []string{"/api/v1/hub/projects", "/p/alpha/api/v1/tools/search", "/api/v1/hub/clean", "/api/v1/tools", "/api/v1"} {
		if rr := get(h, path); rr.Code != http.StatusUnauthorized {
			t.Errorf("%s: got %d, want 401", path, rr.Code)
		}
	}
	// Health and the page itself hold no project data.
	for _, path := range []string{"/api/v1/hub", "/p/alpha/", "/app.js"} {
		if rr := get(h, path); rr.Code != http.StatusOK {
			t.Errorf("%s: got %d, want 200", path, rr.Code)
		}
	}
	// Without a session the root names no project: it serves the page.
	if rr := get(h, "/"); rr.Code != http.StatusOK {
		t.Errorf("/: got %d (%s), want the page", rr.Code, rr.Header().Get("Location"))
	}
}

func TestHubReadsAcceptHeaderOrSession(t *testing.T) {
	t.Parallel()
	h := newTestHub(t, "tok")
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7777/p/alpha/api/v1/tools", nil)
	req.RemoteAddr = "127.0.0.1:50000" // the hub refuses connections from other machines
	req.Header.Set(HubAuthHeader, "tok")
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("header: %d", rr.Code)
	}
	c := get(h, "/p/alpha/?hub_token=tok").Result().Cookies()
	if len(c) != 1 {
		t.Fatalf("no cookie: %v", c)
	}
	if rr := get(h, "/p/alpha/api/v1/tools", c[0]); rr.Code != http.StatusOK {
		t.Fatalf("cookie: %d", rr.Code)
	}
	forged := &http.Cookie{Name: SessionCookie, Value: strings.Repeat("0", len(c[0].Value))}
	if rr := get(h, "/p/alpha/api/v1/tools", forged); rr.Code != http.StatusUnauthorized {
		t.Fatalf("forged cookie: %d", rr.Code)
	}
	if strings.Contains(c[0].Value, "tok") {
		t.Fatal("the cookie must not hold the token itself")
	}
}

func TestHubLoginSetsCookieAndStripsToken(t *testing.T) {
	t.Parallel()
	h := newTestHub(t, "tok")
	rr := get(h, "/?hub_token=tok")
	c := rr.Result().Cookies()
	if rr.Code != http.StatusOK || len(c) != 1 || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode || c[0].Path != "/" {
		t.Fatalf("%d %v", rr.Code, c)
	}
	if next, _ := pagekeytest.Parse(rr); next != "/" || strings.Contains(rr.Body.String(), "hub_token") {
		t.Fatal("token must not stay in the URL")
	}
	rr = get(h, "/p/alpha/?hub_token=tok&x=1")
	if loc, _ := pagekeytest.Parse(rr); rr.Code != http.StatusOK || loc != "/p/alpha/?x=1" {
		t.Fatalf("%d %q", rr.Code, loc)
	}
	// A wrong token sets nothing, and still leaves the address.
	rr = get(h, "/p/alpha/?hub_token=nope")
	if len(rr.Result().Cookies()) != 0 || strings.Contains(rr.Header().Get("Location"), "hub_token") {
		t.Fatalf("wrong token: %d %v %q", rr.Code, rr.Result().Cookies(), rr.Header().Get("Location"))
	}
}

func TestLoginCodeIsSingleUse(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHubIn(t, "tok", dir)
	code, err := WriteLoginCode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 64 {
		t.Fatalf("code %q", code)
	}
	fi, err := os.Stat(filepath.Join(dir, code))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("code file: %v %v", fi, err)
	}
	rr := get(h, "/login?code="+code+"&next=/p/alpha/")
	if next, _ := pagekeytest.Parse(rr); rr.Code != http.StatusOK || len(rr.Result().Cookies()) != 1 || next != "/p/alpha/" {
		t.Fatalf("first: %d %v %q", rr.Code, rr.Result().Cookies(), next)
	}
	if rr := get(h, "/p/alpha/api/v1/tools", rr.Result().Cookies()[0]); rr.Code != http.StatusOK {
		t.Fatalf("the cookie from a code does not read: %d", rr.Code)
	}
	if rr := get(h, "/login?code="+code); rr.Code != http.StatusUnauthorized || len(rr.Result().Cookies()) != 0 {
		t.Fatalf("second: %d", rr.Code)
	}
}

func TestLoginCodeExpires(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHubIn(t, "tok", dir)
	code, err := WriteLoginCode(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * LoginCodeTTL)
	if err := os.Chtimes(filepath.Join(dir, code), old, old); err != nil {
		t.Fatal(err)
	}
	if rr := get(h, "/login?code="+code); rr.Code != http.StatusUnauthorized {
		t.Fatalf("expired: %d", rr.Code)
	}
}

func TestLoginRefusesBadCodeAndForeignNext(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHubIn(t, "tok", dir)
	for _, c := range []string{"", "../x", strings.Repeat("g", 64)} {
		if rr := get(h, "/login?code="+c); rr.Code != http.StatusUnauthorized {
			t.Errorf("code %q: %d", c, rr.Code)
		}
	}
	code, err := WriteLoginCode(dir)
	if err != nil {
		t.Fatal(err)
	}
	rr := get(h, "/login?code="+code+"&next=//evil.example/")
	if loc, _ := pagekeytest.Parse(rr); rr.Code != http.StatusOK || loc != "/" {
		t.Fatalf("next: %d %q", rr.Code, loc)
	}
}

// A token in the address of a path that reads as another host ("//host/")
// never redirects there, whether or not the token is right.
func TestHubLoginStaysOnTheHub(t *testing.T) {
	t.Parallel()
	h := newTestHub(t, "tok")
	for _, target := range []string{"//evil.example/?hub_token=nope", "//evil.example/?hub_token=tok"} {
		rr := get(h, target)
		loc, _ := pagekeytest.Parse(rr)
		if rr.Code == http.StatusFound { // a wrong token is sent on without a session
			loc = rr.Header().Get("Location")
		}
		if loc != "/" {
			t.Errorf("%s: %d %q, want to go on to /", target, rr.Code, loc)
		}
	}
}

// A browser drops a tab or other control character from an address, so
// "/<TAB>/evil.example" would land on "//evil.example", another host.
func TestLocalPathRefusesControlCharacters(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"/\t/evil.example/", "/\x00/evil.example/", "/\x7f/evil.example/", "/a\nb"} {
		if got := localPath(p); got != "/" {
			t.Errorf("localPath(%q) = %q, want /", p, got)
		}
	}
	if got := localPath("/repo/main?tab=graph"); got != "/repo/main?tab=graph" {
		t.Errorf("a local path was changed to %q", got)
	}
}
