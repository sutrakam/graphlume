// Package studio serves GraphLume Studio, the web application: an embedded,
// build-step-free front end plus the guard around it. It has no data routes of
// its own; every figure comes from the tool endpoint under /api/v1, which this
// package forwards to the handler it is given.
//
// Besides the assets and the forwarded API it answers two small routes of its
// own, both under /api/v1/studio/: capabilities (what this server can do) and,
// only when writes are enabled, session (the per-process write token).
//
// See README.md in this directory for the build contract.
package studio

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"time"
)

//go:embed all:assets
var assets embed.FS

// Options configures Handler.
type Options struct {
	// AllowWrites enables the /api/v1/studio/write/ surface. Default false.
	AllowWrites bool
	// Version is reported by the capabilities route.
	Version string

	// Revision, when set, turns on the answer cache (see cache.go). The cache
	// answers from memory without asking api again, so it may only wrap an
	// api with no per-caller authorisation; see PerCallerAuth. It must
	// return a string that changes whenever anything a cached answer is drawn
	// from may have changed: the index file and the commit at HEAD. It is
	// read on every cacheable call, so it must be cheap (a stat, a ref read).
	// Empty means "unknown", and the call is not cached.
	Revision func(context.Context) string

	// WarmContext, when set with Revision, starts the warm-up: the screens'
	// opening questions are asked in the background so the first visit to
	// each is answered from memory, and the cache is refilled after a
	// re-index. It stops when the context ends. The warm-up never delays the
	// page: assets and the person's own calls are served throughout.
	WarmContext context.Context
	// BeforeWarm runs beside the warm-up, for loading what many tools share.
	BeforeWarm func(context.Context)
	// OnWarm is told when the warm-up has finished.
	OnWarm func(took time.Duration, calls int)

	// PerCallerAuth must be set when api authorises each caller (tokens,
	// roles). The answer cache would serve one caller's answer to another
	// without those checks, so Handler refuses to build a cache over such an
	// api: setting it together with Revision panics.
	PerCallerAuth bool
}

// Handler serves the embedded assets, forwards APIPrefix to api, and answers
// the studio routes, all behind the guard. The guard wraps everything, the
// answer cache included, so a cached answer passes the same Host, Origin and
// Sec-Fetch-Site checks as a computed one. The cache (Options.Revision) must
// only wrap an api with no per-caller authorisation: see Options.PerCallerAuth.
func Handler(api http.Handler, opts Options) http.Handler {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		panic("studio: embedded assets are missing: " + err.Error())
	}
	token := newToken()

	tools := api
	var cache *answerCache
	if opts.Revision != nil && opts.PerCallerAuth {
		panic("studio: the answer cache cannot wrap an API that authorises per caller")
	}
	if opts.Revision != nil {
		cache = newAnswerCache(api, opts.Revision)
		tools = cache
		if opts.WarmContext != nil {
			cache.startWarm(opts.WarmContext, opts.BeforeWarm, opts.OnWarm)
		}
	}

	mux := http.NewServeMux()
	mux.Handle(APIPrefix, api)
	mux.Handle(APIPrefix+"/", api)
	// The exact path too: without it the mux would answer the tool list with
	// a redirect to the prefix pattern below.
	mux.Handle(APIPrefix+"/tools", api)
	mux.Handle(APIPrefix+"/tools/", tools)
	mux.HandleFunc(studioPrefix, studioRoutes(api, opts, token, cache))
	mux.Handle(writePrefix, writeGate(opts.AllowWrites, token))
	// No method on this pattern: a "GET /" would conflict with the method-less
	// API patterns above.
	mux.HandleFunc("/", serveAssets(http.FileServer(http.FS(sub))))
	return guard(mux)
}

// serveAssets serves the embedded files, read-only.
func serveAssets(files http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "studio's pages are read-only", http.StatusMethodNotAllowed)
			return
		}
		files.ServeHTTP(w, r)
	}
}

// studioRoutes answers /api/v1/studio/*. Unknown paths are 404 here and are
// never forwarded to the tool API.
func studioRoutes(api http.Handler, opts Options, token string, cache *answerCache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case capsPath, sessionPath, revisionPath:
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "read-only route", http.StatusMethodNotAllowed)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}

		if r.URL.Path == revisionPath {
			// What the page's own cache is keyed by. Empty when this server
			// keeps no cache, and then the page keeps none either.
			rev := ""
			if cache != nil {
				if v := cache.currentRevision(r.Context()); v != "" {
					rev = revisionToken(v)
				}
			}
			writeJSON(w, map[string]string{"revision": rev})
			return
		}

		if r.URL.Path == sessionPath {
			// The token exists only when writes do.
			if !opts.AllowWrites {
				http.NotFound(w, r)
				return
			}
			writeJSON(w, map[string]string{"token": token})
			return
		}

		tools := toolNames(api, r)
		writeJSON(w, map[string]any{
			"writes": opts.AllowWrites,
			"tools":  tools,
			"phases": map[string]bool{
				// The folder view is there when the server registers the
				// tool that answers it; a server that does not has no folder
				// numbers to show.
				"structure": hasTool(tools, "structure"),
				"store":     false,
				"events":    false,
				"compare":   false,
				"identity":  false,
			},
			"version": opts.Version,
		})
	}
}

func hasTool(tools []string, name string) bool {
	for _, t := range tools {
		if t == name {
			return true
		}
	}
	return false
}

// toolNames asks api for its registered tools. Any failure yields an empty
// list: capabilities must still answer when the tool listing cannot.
func toolNames(api http.Handler, r *http.Request) []string {
	names := []string{}
	req := httptest.NewRequest(http.MethodGet, APIPrefix+"/tools", nil).WithContext(r.Context())
	req.Host = r.Host
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		return names
	}
	var body struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		return names
	}
	for _, t := range body.Tools {
		if t.Name != "" {
			names = append(names, t.Name)
		}
	}
	return names
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
