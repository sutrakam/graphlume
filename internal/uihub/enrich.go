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
		writeJSON(w, http.StatusAccepted, map[string]any{"project": id, "started": !already, "already_running": already})
		return
	}
	writeErr(w, http.StatusNotFound, "no registered project "+id, nil)
}
