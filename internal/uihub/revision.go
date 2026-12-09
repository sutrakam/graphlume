package uihub

import (
	"fmt"
	"net/http"
	"os"
	"strings"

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
	var rev string
	if s.Revision != nil {
		rev = s.Revision(r.Context(), p)
	} else {
		rev = statRevision(s.Catalog.IndexPath(p.Path))
	}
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
