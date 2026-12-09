package uihub

import (
	"fmt"
	"net/http"
)

// Raising accuracy from the page (U-7). The hub reads every index and writes
// none; what it may do is ask a project's own `graphlume enrich` to run, the
// command resolve starts in the background at a terminal. The Enricher the CLI
// gives it does that. As with cleanup, a project is named only by its
// registry ID, and nothing starts without the hub token. Progress is not
// served here: the page reads the project's upkeep answer.

// An Enricher that also has Queued(root) reports a project waiting for a free
// slot (the hub enriches one project at a time by default); the answer then
// says queued and the page shows it.

// Enricher starts compiler enrichment in a registered project.
type Enricher interface {
	// Start runs `graphlume enrich` in the background for the project at
	// root, whose index is at indexPath. already is true when one was
	// running there; it is asked to run again instead of a second start.
	Start(root, indexPath string) (already bool, err error)
}

func (s *server) enrichStart(w http.ResponseWriter, r *http.Request) {
	if s.Enricher == nil {
		writeErr(w, http.StatusNotFound, "raising accuracy is not available in this hub", nil)
		return
	}
	if !s.authorised(w, r) {
		return
	}
	id := r.PathValue("id")
	ps, err := s.Catalog.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	for _, p := range ps {
		if p.ID != id {
			continue
		}
		if p.Status != StatusIndexed {
			writeNoIndex(w, id, string(p.Status), p.Path)
			return
		}
		already, err := s.Enricher.Start(p.Path, s.Catalog.IndexPath(p.Path))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Sprintf("start compiler enrichment in %s: %v", id, err), map[string]any{"project": id})
			return
		}
		queued := false
		if q, ok := s.Enricher.(interface{ Queued(root string) bool }); ok {
			queued = q.Queued(p.Path)
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"project": id, "started": !already && !queued, "already_running": already && !queued, "queued": queued})
		return
	}
	writeErr(w, http.StatusNotFound, "no registered project "+id, nil)
}
