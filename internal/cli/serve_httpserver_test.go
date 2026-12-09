package cli

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
)

func TestHTTPServerLimits(t *testing.T) {
	parallelTest(t)
	hs := newHTTPServer(http.NotFoundHandler())
	if hs.ReadHeaderTimeout != 10*time.Second || hs.IdleTimeout != 120*time.Second || hs.MaxHeaderBytes != 64<<10 {
		t.Fatalf("ReadHeaderTimeout=%v IdleTimeout=%v MaxHeaderBytes=%d", hs.ReadHeaderTimeout, hs.IdleTimeout, hs.MaxHeaderBytes)
	}
	if hs.WriteTimeout != 0 {
		t.Fatal("a server-wide WriteTimeout cuts every MCP stream")
	}
}

func TestConcurrencyCapRejectsTheOverflowButNotStreams(t *testing.T) {
	parallelTest(t)
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	h := limitConcurrency(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
	}), 1)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, mcpPath, nil))
	}()
	<-started

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, mcpPath, nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("overflow got %d (Retry-After %q), want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}

	// A GET on /mcp is a session's event stream; it lives as long as the
	// session and must not hold a slot.
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, mcpPath, nil))
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("a GET stream was held back by the cap")
	}
	close(release)
	wg.Wait()
}

func TestAPIRequestsHaveAWriteDeadline(t *testing.T) {
	parallelTest(t)
	h := withAPIDeadline(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte("late"))
	}), 50*time.Millisecond)
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp, err := http.Get(srv.URL + restapi.BasePath + "/x")
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
		buf := make([]byte, 8)
		n, _ := resp.Body.Read(buf)
		if string(buf[:n]) == "late" {
			t.Fatal("a response written after the deadline was delivered")
		}
	}

	resp, err = http.Get(srv.URL + mcpPath)
	if err != nil {
		t.Fatalf("an MCP request got the API deadline: %v", err)
	}
	_ = resp.Body.Close()
}
