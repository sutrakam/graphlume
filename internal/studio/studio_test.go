package studio

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const wantCSP = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; " +
	"img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// fakeAPI stands in for restapi.Handler.
func fakeAPI() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/tools", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"profile":"full","tools":[{"name":"callers"},{"name":"impact"}]}`)
	})
	mux.HandleFunc("/api/v1/tools/callers", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "post only", http.StatusMethodNotAllowed)
			return
		}
		_, _ = io.WriteString(w, `{"tool":"callers","text":"ok","is_error":false}`)
	})
	return mux
}

func do(t *testing.T, h http.Handler, method, target string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = "127.0.0.1:7777"
	req.RemoteAddr = "127.0.0.1:50000"
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		if k == "RemoteAddr" {
			req.RemoteAddr = v
			continue
		}
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStudio(t *testing.T) {
	off := Handler(fakeAPI(), Options{Version: "v9"})
	on := Handler(fakeAPI(), Options{AllowWrites: true, Version: "v9"})

	tests := []struct {
		name   string
		h      http.Handler
		method string
		path   string
		hdr    map[string]string
		want   int
	}{
		{"page served", off, "GET", "/", nil, 200},
		{"index served", off, "GET", "/index.html", nil, 301}, // FileServer redirects index.html to ./
		{"head served", off, "HEAD", "/", nil, 200},
		{"post to page", off, "POST", "/", nil, 405},
		{"delete page", off, "DELETE", "/index.html", nil, 405},
		{"foreign host", off, "GET", "/", map[string]string{"Host": "evil.example.com"}, 403},
		{"rebinding host with port", off, "GET", "/api/v1/tools", map[string]string{"Host": "evil.example.com:7777"}, 403},
		{"localhost host", off, "GET", "/", map[string]string{"Host": "localhost:7777"}, 200},
		{"ipv6 loopback host", off, "GET", "/", map[string]string{"Host": "[::1]:7777"}, 200},
		{"cross origin", off, "GET", "/", map[string]string{"Origin": "http://evil.example.com"}, 403},
		{"cross origin post", off, "POST", "/api/v1/tools/callers", map[string]string{"Origin": "http://evil.example.com"}, 403},
		{"same origin", off, "POST", "/api/v1/tools/callers", map[string]string{"Origin": "http://127.0.0.1:7777"}, 200},
		{"sec-fetch cross-site", off, "GET", "/", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"tool endpoint forwarded", off, "POST", "/api/v1/tools/callers", nil, 200},
		{"tool list forwarded", off, "GET", "/api/v1/tools", nil, 200},
		{"capabilities", off, "GET", "/api/v1/studio/capabilities", nil, 200},
		{"capabilities post", off, "POST", "/api/v1/studio/capabilities", nil, 405},
		{"unknown studio route", off, "GET", "/api/v1/studio/nope", nil, 404},
		{"session hidden when writes off", off, "GET", "/api/v1/studio/session", nil, 404},
		{"session when writes on", on, "GET", "/api/v1/studio/session", nil, 200},
		{"write prefix off", off, "POST", "/api/v1/studio/write/reindex", nil, 404},
		{"write prefix off even with a token", off, "POST", "/api/v1/studio/write/reindex", map[string]string{SessionHeader: "x"}, 404},
		{"write without token", on, "POST", "/api/v1/studio/write/reindex", nil, 401},
		{"write with wrong token", on, "POST", "/api/v1/studio/write/reindex", map[string]string{SessionHeader: "wrong"}, 403},
		{"write foreign host", on, "POST", "/api/v1/studio/write/reindex", map[string]string{"Host": "evil.example.com"}, 403},
		// A remote client writes whatever Host it likes; its connection's
		// address is what gives it away.
		{"remote client spoofing a loopback host", off, "GET", "/", map[string]string{"RemoteAddr": "192.0.2.7:51000"}, 403},
		{"remote client asking for the session token", on, "GET", "/api/v1/studio/session", map[string]string{"RemoteAddr": "192.0.2.7:51000"}, 403},
		{"remote client over ipv6", off, "GET", "/", map[string]string{"RemoteAddr": "[2001:db8::1]:51000"}, 403},
		{"ipv6 loopback client", off, "GET", "/", map[string]string{"RemoteAddr": "[::1]:51000"}, 200},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, tc.h, tc.method, tc.path, tc.hdr)
			if rec.Code != tc.want {
				t.Fatalf("%s %s: status %d, want %d (body %q)", tc.method, tc.path, rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	h := Handler(fakeAPI(), Options{})
	for _, tc := range []struct{ method, path string }{
		{"GET", "/"}, {"POST", "/"}, {"GET", "/api/v1/tools"}, {"GET", "/api/v1/studio/capabilities"},
		{"POST", "/api/v1/studio/write/x"}, {"GET", "/missing.js"},
	} {
		rec := do(t, h, tc.method, tc.path, nil)
		hdr := rec.Header()
		if got := hdr.Get("Content-Security-Policy"); got != wantCSP {
			t.Errorf("%s %s CSP = %q, want %q", tc.method, tc.path, got, wantCSP)
		}
		for k, v := range map[string]string{
			"X-Content-Type-Options": "nosniff",
			"Referrer-Policy":        "no-referrer",
			"Cache-Control":          "no-store",
		} {
			if got := hdr.Get(k); got != v {
				t.Errorf("%s %s %s = %q, want %q", tc.method, tc.path, k, got, v)
			}
		}
	}
	// A refused request carries the headers too.
	rec := do(t, h, "GET", "/", map[string]string{"Host": "evil.example.com"})
	if rec.Header().Get("Content-Security-Policy") != wantCSP {
		t.Error("a 403 response is missing the CSP")
	}
}

func TestCapabilitiesShape(t *testing.T) {
	type caps struct {
		Writes  bool            `json:"writes"`
		Tools   []string        `json:"tools"`
		Phases  map[string]bool `json:"phases"`
		Version string          `json:"version"`
	}
	get := func(t *testing.T, h http.Handler) (caps, map[string]json.RawMessage) {
		t.Helper()
		rec := do(t, h, "GET", "/api/v1/studio/capabilities", nil)
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("content type = %q", ct)
		}
		var c caps
		if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		var raw map[string]json.RawMessage
		_ = json.Unmarshal(rec.Body.Bytes(), &raw)
		return c, raw
	}

	c, raw := get(t, Handler(fakeAPI(), Options{Version: "v1.2.3"}))
	if c.Writes {
		t.Error("writes should default to false")
	}
	if len(c.Tools) != 2 || c.Tools[0] != "callers" || c.Tools[1] != "impact" {
		t.Errorf("tools = %v", c.Tools)
	}
	if c.Version != "v1.2.3" {
		t.Errorf("version = %q", c.Version)
	}
	// The fake API registers no structure tool, so that phase is off.
	want := map[string]bool{"structure": false, "store": false, "events": false, "compare": false, "identity": false}
	if len(c.Phases) != len(want) {
		t.Errorf("phases = %v", c.Phases)
	}
	for k, v := range want {
		if got, ok := c.Phases[k]; !ok || got != v {
			t.Errorf("phase %q = %v (present %v), want %v", k, got, ok, v)
		}
	}
	for _, k := range []string{"writes", "tools", "phases", "version"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("missing key %q", k)
		}
	}

	// The structure phase follows the structure tool.
	withStructure := http.NewServeMux()
	withStructure.HandleFunc("/api/v1/tools", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"profile":"full","tools":[{"name":"callers"},{"name":"structure"}]}`)
	})
	if c, _ = get(t, Handler(withStructure, Options{})); !c.Phases["structure"] {
		t.Error("phase structure should be on when the structure tool is registered")
	}

	// A tool listing that fails yields [], never null.
	failing := http.NewServeMux()
	failing.HandleFunc("/api/v1/tools", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", 500) })
	c, raw = get(t, Handler(failing, Options{}))
	if string(raw["tools"]) != "[]" || len(c.Tools) != 0 {
		t.Errorf("tools on failure = %s", raw["tools"])
	}

	c, _ = get(t, Handler(fakeAPI(), Options{AllowWrites: true}))
	if !c.Writes {
		t.Error("writes should be true when allowed")
	}
}

func TestSessionTokenGatesWrites(t *testing.T) {
	h := Handler(fakeAPI(), Options{AllowWrites: true})
	rec := do(t, h, "GET", "/api/v1/studio/session", nil)
	var s struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || len(s.Token) < 32 {
		t.Fatalf("token = %q, err %v", s.Token, err)
	}
	// The right token passes the gate; no write handler exists, so 404.
	rec = do(t, h, "POST", "/api/v1/studio/write/reindex", map[string]string{SessionHeader: s.Token})
	if rec.Code != http.StatusNotFound {
		t.Errorf("valid token: status %d, want 404 (no handlers yet)", rec.Code)
	}
	// The token is not exposed anywhere else.
	rec = do(t, h, "GET", "/api/v1/studio/capabilities", nil)
	if strings.Contains(rec.Body.String(), s.Token) {
		t.Error("the token leaked into capabilities")
	}
	// A different handler instance has a different token.
	var s2 struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(do(t, Handler(fakeAPI(), Options{AllowWrites: true}), "GET", "/api/v1/studio/session", nil).Body.Bytes(), &s2)
	if s2.Token == s.Token {
		t.Error("tokens must be random per handler")
	}
}

func TestAssetsEmbedded(t *testing.T) {
	rec := do(t, Handler(fakeAPI(), Options{}), "GET", "/", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<html") {
		t.Fatalf("index not served: %d %q", rec.Code, rec.Body.String())
	}
}
