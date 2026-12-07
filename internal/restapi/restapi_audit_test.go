package restapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

func withLimitTool(f *fakeInvoker) *fakeInvoker {
	f.tools = append(f.tools, mcp.ToolInfo{
		Name:        "hotspots",
		Description: "Rank files by churn.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"},"weight":{"type":"number"}}}`),
	})
	return f
}

// Arguments that are a JSON object but cannot be decoded into the tool's
// arguments are the client's mistake: 400 bad_request with a plain message,
// never a 500 and never a Go decoder's error text.
func TestArgumentsThatCannotBeDecodedAre400(t *testing.T) {
	for _, body := range []string{
		`{"limit":1e400}`,
		`{"limit":1e20}`,
		`{"limit":-1e20}`,
		`{"limit":5,"weight":1e400}`,
		`{"filter":{"deep":[1e999]}}`,
	} {
		fake := withLimitTool(newFake())
		srv := serve(t, fake)
		resp, out := do(t, http.MethodPost, srv.URL+BasePath+"/tools/hotspots", body)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400\n%s", body, resp.StatusCode, out)
			continue
		}
		e := decode[ErrorResponse](t, out)
		if e.Error.Code != "bad_request" || strings.Contains(e.Error.Message, "Go value") || strings.Contains(e.Error.Message, "json:") {
			t.Errorf("%s: error = %+v", body, e.Error)
		}
		if fake.lastName != "" {
			t.Errorf("%s: the tool was called with arguments it cannot decode", body)
		}
	}
	// In range, and a large number where the schema takes any number, pass.
	for _, body := range []string{`{"limit":9007199254740993}`, `{"weight":1e300}`, `{"limit":2.5}`} {
		fake := withLimitTool(newFake())
		srv := serve(t, fake)
		if resp, out := do(t, http.MethodPost, srv.URL+BasePath+"/tools/hotspots", body); resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d, want the tool to answer\n%s", body, resp.StatusCode, out)
		}
	}
}

// The comment in call says an internal failure is logged; it must be.
func TestInternalCallErrorsAreLogged(t *testing.T) {
	fake := newFake()
	fake.callErr = errors.New("transport closed at /private/path")
	var buf bytes.Buffer
	srv := httptest.NewServer(Handler(fake, Info{Project: "demo", Version: "1", Profile: "standard",
		Log: slog.New(slog.NewTextHandler(&buf, nil))}))
	t.Cleanup(srv.Close)
	resp, body := do(t, http.MethodPost, srv.URL+BasePath+"/tools/callers", `{"name":"Save"}`)
	if resp.StatusCode != http.StatusInternalServerError || strings.Contains(body, "/private/path") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if !strings.Contains(buf.String(), "transport closed at /private/path") || !strings.Contains(buf.String(), "callers") {
		t.Errorf("the internal error was not logged: %q", buf.String())
	}
}

// Mounted under a prefix (the hub serves a project at /p/<id>/api/v1), the
// index's links and the OpenAPI document point at that prefix, not at the
// home project's /api/v1.
func TestLinksFollowTheMountPrefix(t *testing.T) {
	api := Handler(newFake(), Info{Project: "demo", Version: "1", Profile: "standard"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.ServeHTTP(w, WithPrefix(r, "/p/my%20proj"))
	}))
	t.Cleanup(srv.Close)
	_, body := do(t, http.MethodGet, srv.URL+BasePath, "")
	links := decode[struct {
		Links map[string]string `json:"links"`
	}](t, body).Links
	if links["tools"] != "/p/my%20proj/api/v1/tools" || links["openapi"] != "/p/my%20proj/api/v1/openapi.json" ||
		links["call"] != "/p/my%20proj/api/v1/tools/{name}" {
		t.Errorf("links = %v", links)
	}
	_, body = do(t, http.MethodGet, srv.URL+BasePath+"/openapi.json", "")
	doc := decode[struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
	}](t, body)
	if len(doc.Servers) != 1 || doc.Servers[0].URL != "/p/my%20proj" {
		t.Errorf("servers = %+v", doc.Servers)
	}
}
