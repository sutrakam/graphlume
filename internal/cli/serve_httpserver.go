package cli

import (
	"net/http"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
)

const (
	// maxConcurrentRequests bounds requests being served at once. Each tool
	// call holds a database connection and can walk the graph; without a
	// bound, a client (or a token leaked to many) queues work until memory
	// runs out.
	maxConcurrentRequests = 32
	// apiWriteTimeout bounds one REST API response. MCP requests are not
	// given one: the GET event stream lives as long as the session.
	apiWriteTimeout = 60 * time.Second
)

// newHTTPServer is the server serveHTTP runs. No WriteTimeout: it would cut
// every MCP event stream. Slow clients are bounded by ReadHeaderTimeout on
// the way in, by IdleTimeout between requests, and per request by
// withAPIDeadline.
func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           limitConcurrency(withAPIDeadline(h, apiWriteTimeout), maxConcurrentRequests),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
}

// limitConcurrency serves at most n requests at once and answers the rest
// 503 with Retry-After at once, rather than queueing them. A GET on the MCP
// path is a session's event stream: it is idle most of its life, so it does
// not take a slot.
func limitConcurrency(next http.Handler, n int) http.Handler {
	slots := make(chan struct{}, n)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && isMCPPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "server busy; retry shortly", http.StatusServiceUnavailable)
		}
	})
}

// withAPIDeadline sets a write deadline on each REST API request, through the
// connection the request arrived on, so one slow client cannot hold a
// connection forever. Other paths are untouched.
func withAPIDeadline(next http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, restapi.BasePath) {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
		}
		next.ServeHTTP(w, r)
	})
}

// isMCPPath reports whether p is the MCP endpoint, with or without the
// /mcp/<token> form.
func isMCPPath(p string) bool {
	return p == mcpPath || strings.HasPrefix(p, mcpPath+"/")
}
