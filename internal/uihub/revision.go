package uihub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/answercache"
)

// revision answers GET /p/<id>/api/v1/revision: the state token the project's
// answers are keyed by (see answercache.RevisionHeader), read without opening
// a runtime. The page polls it, so a tab left open costs a few stats, never
// a runtime build or an index open. An unattached or unindexed project
// answers as any other API route does, so the page learns why.
func (s *server) revision(w http.ResponseWriter, r *http.Request, id string) {
	p, ok := s.Live.Lookup(id)
	if !ok {
		s.serveAPI(w, r, id, "/api/v1/revision")
		return
	}
	if p.Status != StatusIndexed || !isDir(p.Path) {
		s.serveAPI(w, r, id, "/api/v1/revision")
		return
	}
	rev := s.revisionOf(r.Context(), p)
	w.Header().Set(answercache.RevisionHeader, rev)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"project": id, "revision": rev})
}

// statRevision is the index file's and its write-ahead log's size and
// modification time (the CLI wires in the fuller token, with HEAD and the
// project configuration): any write to the index, by any process, moves one.
func statRevision(dbPath string) string {
	var b strings.Builder
	for _, f := range []string{dbPath, dbPath + "-wal"} {
		if fi, err := os.Stat(f); err == nil {
			fmt.Fprintf(&b, "%d.%d;", fi.Size(), fi.ModTime().UnixNano())
		} else {
			b.WriteString("-;")
		}
	}
	return b.String()
}

func (s *server) revisionOf(ctx context.Context, p Project) string {
	if s.Revision != nil {
		return s.Revision(ctx, p)
	}
	return statRevision(s.Catalog.IndexPath(p.Path))
}

// eventsEvery is how often an open events stream looks at the revision, and
// eventsKeepAlive how often it writes a comment so a proxy does not close it.
var (
	eventsEvery     = 2 * time.Second
	eventsKeepAlive = 25 * time.Second
)

// events answers GET /p/<id>/api/v1/events: a server-sent event stream that
// says the project's revision when it opens and again each time it moves, so
// an open page learns of a change without polling. It reads the same cheap
// token as revision (no runtime is opened). The client reconnects with its
// own backoff; the stream asks for 3 s first.
func (s *server) events(w http.ResponseWriter, r *http.Request, id string) {
	p, ok := s.Live.Lookup(id)
	if !ok || p.Status != StatusIndexed || !isDir(p.Path) {
		s.serveAPI(w, r, id, "/api/v1/events")
		return
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if rc.Flush() != nil {
		return
	}
	write := func(format string, args ...any) bool {
		// The server's write timeout would end a long stream; move it per write.
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	send := func(rev string) bool {
		b, _ := json.Marshal(map[string]any{"project": id, "revision": rev})
		return write("event: revision\ndata: %s\n\n", b)
	}
	last := s.revisionOf(r.Context(), p)
	if !write("retry: 3000\n\n") || !send(last) {
		return
	}
	tick := time.NewTicker(eventsEvery)
	defer tick.Stop()
	keep := time.NewTicker(eventsKeepAlive)
	defer keep.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keep.C:
			if !write(": keep-alive\n\n") {
				return
			}
		case <-tick.C:
			cur, ok := s.Live.Lookup(id)
			if !ok || cur.Status != StatusIndexed {
				return // the page reconnects and learns why from the API
			}
			if rev := s.revisionOf(r.Context(), cur); rev != last {
				last = rev
				if !send(rev) {
					return
				}
			}
		}
	}
}
