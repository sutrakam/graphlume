package uihub

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// maxSourceLines caps one answer: the page asks for a range, and a file page
// that wants more asks again.
const maxSourceLines = 2000

// sourceLine is one numbered line of a stored file.
type sourceLine struct {
	N    int    `json:"n"`
	Text string `json:"text"`
}

// source answers GET /p/<id>/api/v1/source?path=&from=&to=: the lines of one
// file as the index stored them. The text was redacted when it was indexed
// and is read from the index, never from the working copy, so a source view
// cannot show what the index kept out. Like the revision poll it opens the
// index read-only and builds no runtime. Lines are numbered from 1; from and
// to are inclusive and default to the whole file, up to maxSourceLines.
func (s *server) source(w http.ResponseWriter, r *http.Request, id string) {
	p, ok := s.Live.Lookup(id)
	if !ok || p.Status != StatusIndexed || !isDir(p.Path) {
		s.serveAPI(w, r, id, "/api/v1/source")
		return
	}
	q := r.URL.Query()
	path := q.Get("path")
	if path == "" {
		writeErr(w, http.StatusBadRequest, "source needs a path, as the index records it", nil)
		return
	}
	from, to := 1, 0
	for _, f := range []struct {
		key string
		dst *int
	}{{"from", &from}, {"to", &to}} {
		if v := q.Get(f.key); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				writeErr(w, http.StatusBadRequest, f.key+" is a line number, 1 or more", nil)
				return
			}
			*f.dst = n
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	db, err := store.Open(ctx, store.Options{Path: s.Catalog.IndexPath(p.Path), FastReadOnly: true})
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "the index could not be opened: "+err.Error(), nil)
		return
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil || run == nil {
		writeErr(w, http.StatusNotFound, "the index has no committed run", nil)
		return
	}
	text, found, err := reg.FileText(ctx, run.ID, path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	if !found {
		writeErr(w, http.StatusNotFound, "the index holds no text for "+path+" (not indexed, too large, binary or withheld)", nil)
		return
	}

	all := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text == "" {
		all = nil
	}
	if to == 0 || to > len(all) {
		to = len(all)
	}
	if to-from+1 > maxSourceLines {
		to = from + maxSourceLines - 1
	}
	lines := []sourceLine{}
	for n := from; n <= to; n++ {
		lines = append(lines, sourceLine{N: n, Text: strings.TrimSuffix(all[n-1], "\r")})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"project": id, "path": path, "from": from, "to": to, "total_lines": len(all), "lines": lines,
	})
}
