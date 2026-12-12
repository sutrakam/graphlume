package cli

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// pathTokenHandler is the HTTP handler, called directly so a test can say
// where a request came from (RemoteAddr), which a real listener decides.
func pathTokenHandler(t *testing.T, opts httpServeOptions) http.Handler {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, time.Now().Unix); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	srv, err := devmcp.New(devmcp.Deps{
		Registry: registry.New(db),
		Graph:    graph.New(db),
		Config:   config.Config{MCPProfile: config.MCPMinimal},
	})
	if err != nil {
		t.Fatalf("build mcp server: %v", err)
	}
	opts.Token = testToken
	return newHTTPMCPHandler(srv.SDK(), opts, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func pathTokenRequest(h http.Handler, path, remote string, headers map[string]string) (int, string) {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Host = "127.0.0.1:7788"
	req.RemoteAddr = remote
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

const pathTokenForTest = "fedcba9876543210fedcba9876543210"

// The URL form of the token leaks into proxy and tunnel logs. It is answered
// for a request from this machine; one that arrived through a tunnel or proxy
// needs the header, or a separate path token the user opted into.
func TestPathTokenIsLocalOnlyByDefault(t *testing.T) {
	parallelTest(t)
	h := pathTokenHandler(t, httpServeOptions{AllowedHosts: []string{"tunnel.example"}})
	local := "127.0.0.1:50000"

	if code, _ := pathTokenRequest(h, mcpPath+"/"+testToken, local, nil); code == http.StatusUnauthorized || code == http.StatusForbidden {
		t.Fatalf("a local client using the path form got %d", code)
	}
	for name, tc := range map[string]struct {
		remote  string
		headers map[string]string
	}{
		"through an allowed tunnel host": {local, map[string]string{"Host": "tunnel.example"}},
		"forwarded by a proxy":           {local, map[string]string{"X-Forwarded-For": "203.0.113.9"}},
		"cloudflare tunnel":              {local, map[string]string{"Cf-Connecting-Ip": "203.0.113.9"}},
		"from another machine":           {"203.0.113.9:4000", nil},
	} {
		code, body := pathTokenRequest(h, mcpPath+"/"+testToken, tc.remote, tc.headers)
		if code != http.StatusUnauthorized || !strings.Contains(body, "--allow-path-token-remote") {
			t.Errorf("%s: path form got %d %q; want 401 naming --allow-path-token-remote", name, code, body)
		}
	}
	// The header form is unaffected.
	if code, _ := pathTokenRequest(h, mcpPath, local, map[string]string{
		"Host": "tunnel.example", "Authorization": "Bearer " + testToken,
	}); code == http.StatusUnauthorized || code == http.StatusForbidden {
		t.Fatalf("bearer header through the tunnel got %d", code)
	}
}

// With the opt-in, a remote request may carry the separate path token, and
// never the bearer token.
func TestPathTokenRemoteOptInUsesItsOwnToken(t *testing.T) {
	parallelTest(t)
	h := pathTokenHandler(t, httpServeOptions{AllowedHosts: []string{"tunnel.example"}, PathToken: pathTokenForTest})
	via := map[string]string{"Host": "tunnel.example"}
	if code, _ := pathTokenRequest(h, mcpPath+"/"+pathTokenForTest, "127.0.0.1:50000", via); code == http.StatusUnauthorized {
		t.Fatal("the path token was refused through the tunnel")
	}
	if code, _ := pathTokenRequest(h, mcpPath+"/"+testToken, "127.0.0.1:50000", via); code != http.StatusUnauthorized {
		t.Fatalf("the bearer token was accepted in a remote URL (%d); only the path token may be", code)
	}
}

func TestRequestIsLocal(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		host, remote string
		hdr          string
		want         bool
	}{
		{"127.0.0.1:7788", "127.0.0.1:1", "", true},
		{"localhost:7788", "[::1]:1", "", true},
		{"tunnel.example", "127.0.0.1:1", "", false},
		{"127.0.0.1:7788", "192.0.2.4:1", "", false},
		{"127.0.0.1:7788", "127.0.0.1:1", "X-Forwarded-For", false},
		{"127.0.0.1:7788", "127.0.0.1:1", "Forwarded", false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/mcp/x", nil)
		r.Host, r.RemoteAddr = tc.host, tc.remote
		if tc.hdr != "" {
			r.Header.Set(tc.hdr, "203.0.113.9")
		}
		if got := requestIsLocal(r); got != tc.want {
			t.Errorf("host %s remote %s header %q: local = %v, want %v", tc.host, tc.remote, tc.hdr, got, tc.want)
		}
	}
}
