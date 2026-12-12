package uihub

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A tool call through the hub is recorded by the same auditor the REST API
// uses: tool, outcome and the argument shape, never the argument values, and
// the transport says it came through the portal. Reads of other routes are not
// tool calls.
func TestHubCallsAudited(t *testing.T) {
	t.Parallel()
	cat, ids := fixture(t)
	f := newFakeBuilds()
	f.h = func(string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "{}")
		})
	}
	rts := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	live := NewLive(cat, rts.Retire)
	var buf lockedBuf
	h := Handler(Options{Catalog: cat, Live: live, Runtimes: rts, HomeProject: ids.indexed, Version: "test", Token: "t0k3n",
		Addr: func() string { return "127.0.0.1:0" }, Audit: mcp.NewAuditLog(&buf)})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	post := func(path, body string) {
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(HubAuthHeader, "t0k3n")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
	}
	post("/p/"+ids.indexed+"/api/v1/tools/search", `{"query":"top-secret-needle"}`)
	got := buf.String()
	for _, want := range []string{`"tool":"search"`, `"transport":"portal"`, `"outcome":"ok"`, `"arg_shape"`, `"query"`} {
		if !strings.Contains(got, want) {
			t.Errorf("audit line lacks %s: %q", want, got)
		}
	}
	if strings.Contains(got, "top-secret-needle") {
		t.Errorf("the audit line holds an argument value: %q", got)
	}
	if n := strings.Count(got, "\n"); n != 1 {
		t.Errorf("%d lines for one call: %q", n, got)
	}
}
