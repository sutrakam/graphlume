package cli

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sutrakam/graphlume/internal/pagekey/pagekeytest"
)

func studioGateFor(t *testing.T) (http.Handler, string) {
	t.Helper()
	token, err := newHubToken()
	if err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("studio")) })
	return newStudioGate(token, next), token
}

// A login whose own path reads as another host is sent to "/", never there.
func TestStudioLoginStaysOnTheServer(t *testing.T) {
	parallelTest(t)
	h, token := studioGateFor(t)
	rec := gateDo(h, "http://127.0.0.1//evil.example/?token="+token, nil)
	if loc, _ := pagekeytest.Parse(rec); rec.Code != http.StatusOK || loc != "/" {
		t.Fatalf("login on //evil.example/: %d %q, want to go on to /", rec.Code, loc)
	}
}

func gateDo(h http.Handler, target string, c *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Another user on the machine can reach the loopback port but holds neither
// the token nor the session cookie it is traded for: 401, nothing served.
func TestLocalServeRejectsOtherUser(t *testing.T) {
	parallelTest(t)
	h, token := studioGateFor(t)

	if rec := gateDo(h, "/", nil); rec.Code != http.StatusUnauthorized || rec.Body.String() == "studio" {
		t.Fatalf("no cookie: code %d body %q, want 401 and nothing served", rec.Code, rec.Body.String())
	}
	if rec := gateDo(h, "/", &http.Cookie{Name: studioCookie, Value: "guess"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong cookie: code %d, want 401", rec.Code)
	}
	if rec := gateDo(h, "/?token=wrong", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: code %d, want 401", rec.Code)
	}

	rec := gateDo(h, "/screen?token="+token+"&x=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: code %d, want 200", rec.Code)
	}
	if loc, _ := pagekeytest.Parse(rec); loc != "/screen?x=1" {
		t.Fatalf("redirect %q still carries the token", loc)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie missing or not HttpOnly/Strict: %v", cookies)
	}
	if cookies[0].Value == token {
		t.Fatal("the cookie must not be the token itself")
	}
	if rec := gateDo(h, "/screen", cookies[0]); rec.Code != http.StatusOK || rec.Body.String() != "studio" {
		t.Fatalf("with cookie: code %d body %q", rec.Code, rec.Body.String())
	}
	// The cookie reaches every port of the machine; alone it opens no data.
	if rec := gateDo(h, "/api/v1/tools", cookies[0]); rec.Code != http.StatusUnauthorized {
		t.Fatalf("the API with the cookie alone: code %d, want 401", rec.Code)
	}
}
