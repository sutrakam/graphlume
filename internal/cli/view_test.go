package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/pagekey"
	"github.com/sutrakam/graphlume/internal/pagekey/pagekeytest"
)

// viewFixture is a gate over a handler that answers 200 "ok", with a known
// token and the paths a tiny index holds.
func viewFixture() (*viewGate, http.Handler) {
	allowed := newViewAllowlist([]string{"shop.go", "internal/pay/pay.go"})
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	g := newViewGate("tok-123", allowed, next)
	return g, g
}

func viewDo(h http.Handler, method, target, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	for _, c := range cookies {
		r.AddCookie(c)
		if g, ok := h.(*viewGate); ok {
			r.Header.Set(pagekey.Header, g.page)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func viewLogin(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	w := viewDo(h, http.MethodGet, "/?token=tok-123", "")
	if next, key := pagekeytest.Parse(w); w.Code != http.StatusOK || next != "/" || key == "" {
		t.Fatalf("login: %d, goes on to %q with key %q", w.Code, next, key)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == viewCookie {
			if !c.HttpOnly {
				t.Fatal("session cookie must be HttpOnly")
			}
			return c
		}
	}
	t.Fatal("login set no session cookie")
	return nil
}

func TestViewTokenRequired(t *testing.T) {
	_, h := viewFixture()
	if w := viewDo(h, http.MethodGet, "/", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d, want 401", w.Code)
	}
	if w := viewDo(h, http.MethodGet, "/?token=wrong", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d, want 401", w.Code)
	}
	if w := viewDo(h, http.MethodGet, "/", "", &http.Cookie{Name: viewCookie, Value: "guess"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("forged cookie: %d, want 401", w.Code)
	}
	c := viewLogin(t, h)
	if w := viewDo(h, http.MethodGet, "/", "", c); w.Code != http.StatusOK {
		t.Fatalf("with session: %d, want 200", w.Code)
	}
	// One time: the same URL does not log a second browser in.
	if w := viewDo(h, http.MethodGet, "/?token=tok-123", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("replayed token: %d, want 401", w.Code)
	}
}

func TestViewReadOnly(t *testing.T) {
	_, h := viewFixture()
	c := viewLogin(t, h)
	for _, m := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		if w := viewDo(h, m, "/api/v1/tools/search", "{}", c); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d, want 405", m, w.Code)
		}
	}
	// A POST is how the page calls a (read-only) tool, and nothing else.
	if w := viewDo(h, http.MethodPost, "/", "{}", c); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST to a page: %d, want 405", w.Code)
	}
	if w := viewDo(h, http.MethodPost, "/api/v1/tools/search", `{"query":"x"}`, c); w.Code != http.StatusOK {
		t.Errorf("tool call: %d, want 200", w.Code)
	}
	// The editing tools write; they are refused by name, path or no path.
	for _, tool := range []string{"replace_symbol_body", "insert_after_symbol", "delete_symbol"} {
		if w := viewDo(h, http.MethodPost, "/api/v1/tools/"+tool, `{"name":"Save"}`, c); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", tool, w.Code)
		}
	}
}

func TestViewAllowlist(t *testing.T) {
	_, h := viewFixture()
	c := viewLogin(t, h)
	call := func(body string) int {
		return viewDo(h, http.MethodPost, "/api/v1/tools/skeleton", body, c).Code
	}
	for _, ok := range []string{
		`{"path":"shop.go"}`, `{"path":"./shop.go"}`, `{"file":"internal/pay/pay.go"}`,
		`{"path":"internal/pay"}`, `{"path":"."}`, `{"name":"Save"}`, `{"files":["shop.go","internal/pay/pay.go"]}`,
	} {
		if got := call(ok); got != http.StatusOK {
			t.Errorf("%s: %d, want 200", ok, got)
		}
	}
	for _, bad := range []string{
		`{"path":"go.mod"}`, `{"path":"/etc/passwd"}`, `{"path":"../secret"}`, `{"path":"shop.go/../../x"}`,
		`{"file":".env"}`, `{"files":["shop.go","other.go"]}`, `{"path":"internal/pay/../../.env"}`,
		`{"Path":"/etc/passwd"}`, `{"FILE":".env"}`, `{"File_Path":"go.mod"}`,
		`{"fileſ":["go.mod"]}`,
	} {
		if got := call(bad); got != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", bad, got)
		}
	}
}

func TestViewAllowlistFromIndex(t *testing.T) {
	root := indexedRepo(t)
	paths, err := viewIndexedPaths(t.Context(), projectIndexPath(root))
	if err != nil {
		t.Fatal(err)
	}
	set := newViewAllowlist(paths)
	if !set.allows("shop.go") {
		t.Errorf("shop.go is indexed, paths = %v", paths)
	}
	if set.allows(".graphlume/index.db") || set.allows(".git/config") {
		t.Error("files outside the index must not be allowed")
	}
}

func TestViewResolveTarget(t *testing.T) {
	root := indexedRepo(t)
	got, cleanup, err := resolveViewTarget(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	if got != root {
		t.Errorf("repo dir resolved to %q, want %q", got, root)
	}
	if _, _, err := resolveViewTarget(t.Context(), t.TempDir()); err == nil {
		t.Error("a directory with no index must be refused")
	}
}

// The session cookie reaches every port of the machine; alone it opens no data.
func TestViewCookieAloneReadsNothing(t *testing.T) {
	g, h := viewFixture()
	c := viewLogin(t, h)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tools/search", strings.NewReader(`{"query":"x"}`))
	r.AddCookie(c)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("a tool call with the cookie alone: %d, want 401", w.Code)
	}
}
