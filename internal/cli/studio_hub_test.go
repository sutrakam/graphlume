package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWithStudioServesStudioBesideTheAPI(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "api "+r.URL.Path) })
	h := withStudio(api, "test")
	get := func(p string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Host = "127.0.0.1:1"
		req.RemoteAddr = "127.0.0.1:2"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := get("/api/v1/tools"); code != 200 || body != "api /api/v1/tools" {
		t.Fatalf("api: %d %q", code, body)
	}
	if code, body := get("/studio/"); code != 200 || !strings.Contains(body, "<html") {
		t.Fatalf("studio page: %d %q", code, body)
	}
	if code, body := get("/studio/api/v1/studio/capabilities"); code != 200 || !strings.Contains(body, "version") {
		t.Fatalf("studio caps: %d %q", code, body)
	}
}
