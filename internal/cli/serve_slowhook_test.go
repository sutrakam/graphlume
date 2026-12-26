package cli

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestHeldRequestsDoNotBlockTheServer: a webhook delivery is read before its
// signature can be checked and an event stream is idle for hours; neither may
// use up the slots of the callers that hold a token.
func TestHeldRequestsDoNotBlockTheServer(t *testing.T) {
	for _, held := range []struct{ method, path string }{
		{http.MethodPost, "/hooks/sync/repo"},
		{http.MethodPost, "/hooks/github-app"},
		{http.MethodGet, "/r/repo/mcp"},
		{http.MethodGet, "/mcp"},
	} {
		release, entered := make(chan struct{}), make(chan struct{}, 2*maxConcurrentRequests)
		h := limitConcurrency(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if r.URL.Path == held.path {
				entered <- struct{}{}
				<-release
			}
		}), maxConcurrentRequests)
		var wg sync.WaitGroup
		for range maxConcurrentRequests + 1 {
			wg.Go(func() { h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(held.method, held.path, nil)) })
		}
		for range maxConcurrentHooks {
			<-entered
		}
		time.Sleep(20 * time.Millisecond)
		for _, path := range []string{"/healthz", "/r/repo/api/v1", "/repos"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK {
				t.Errorf("%s while %s requests are held: %d", path, held.path, rec.Code)
			}
		}
		close(release)
		wg.Wait()
	}
}

// The health check answers on a server whose every slot is taken.
func TestHealthNeedsNoSlot(t *testing.T) {
	release, entered := make(chan struct{}), make(chan struct{})
	h := limitConcurrency(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			entered <- struct{}{}
			<-release
		}
	}), 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/slow", nil))
	}()
	<-entered
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, healthPath, nil))
	if rec.Code != http.StatusOK {
		t.Errorf("health: %d", rec.Code)
	}
	close(release)
	<-done
}

func TestInRepo(t *testing.T) {
	for in, want := range map[string]string{
		"/r/a/mcp": "/mcp", "/r/a/api/v1/tools": "/api/v1/tools", "/r/a": "/r/a", "/mcp": "/mcp", "/repos": "/repos", "/r/a/": "/",
	} {
		if got := inRepo(in); got != want {
			t.Errorf("inRepo(%q) = %q, want %q", in, got, want)
		}
	}
}
