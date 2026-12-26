package cli

import (
	"net/http"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/httpx"
	"github.com/sutrakam/graphlume/internal/restapi"
)

const (
	// maxConcurrentRequests bounds requests being served at once. Each tool
	// call holds a database connection and can walk the graph; without a
	// bound, a client (or a token leaked to many) queues work until memory
	// runs out.
	maxConcurrentRequests = 32
	// maxConcurrentHooks bounds webhook deliveries apart from the rest: they
	// are read before their signature can be checked, so anyone who reaches
	// the port can hold one open, and must not hold up those with a token.
	maxConcurrentHooks = 8
	// apiWriteTimeout bounds one REST API response. MCP requests are not
	// given one: the GET event stream lives as long as the session.
	apiWriteTimeout = 60 * time.Second
	// hookPrefix is where every webhook is served.
	hookPrefix = "/hooks/"
)

// newHTTPServer is the server serveHTTP runs. No WriteTimeout: it would cut
// every MCP event stream. Slow clients are bounded by ReadHeaderTimeout on
// the way in, by IdleTimeout between requests, and per request by
// withAPIDeadline.
func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           httpx.LimitUnreadBody(limitConcurrency(withAPIDeadline(h, apiWriteTimeout), maxConcurrentRequests)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
}

// limitConcurrency serves at most n requests at once and answers the rest
// 503 with Retry-After at once, rather than queueing them. A GET on the MCP
// path is a session's event stream: it is idle most of its life, so it does
// not take a slot. Neither does the health check. Webhook deliveries have
// maxConcurrentHooks slots of their own.
func limitConcurrency(next http.Handler, n int) http.Handler {
	all, hooks := make(chan struct{}, n), make(chan struct{}, maxConcurrentHooks)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && (isMCPPath(r.URL.Path) || r.URL.Path == healthPath) {
			next.ServeHTTP(w, r)
			return
		}
		slots := all
		if strings.HasPrefix(r.URL.Path, hookPrefix) {
			slots = hooks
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
		if strings.HasPrefix(inRepo(r.URL.Path), restapi.BasePath) {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
		}
		next.ServeHTTP(w, r)
	})
}

// isMCPPath reports whether p is the MCP endpoint, with or without the
// /mcp/<token> form, of the server or of one repository of it.
func isMCPPath(p string) bool {
	p = inRepo(p)
	return p == mcpPath || strings.HasPrefix(p, mcpPath+"/")
}

// inRepo is p without the /r/<id> a server of many repositories puts before
// each one's paths.
func inRepo(p string) string {
	rest, ok := strings.CutPrefix(p, repoPrefix)
	if !ok {
		return p
	}
	if _, path, ok := strings.Cut(rest, "/"); ok {
		return "/" + path
	}
	return p
}
