package uihub

import (
	"net/http"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// settings answers GET /p/<id>/api/v1/config: the project's effective
// configuration for the keys both the user config and .graphlume.yml can set,
// each with the layer that decided it (user, repo or default), and the
// warnings raised where the repository's layer was held back. It reads the
// config files and changes nothing; no runtime is built. Only GET is served.
func (s *server) settings(w http.ResponseWriter, r *http.Request, id string) {
	p, ok := s.Live.Lookup(id)
	if !ok || !isDir(p.Path) {
		s.serveAPI(w, r, id, "/api/v1/config")
		return
	}
	eff, err := config.Effective(p.Path, config.LoadOptions{OSPolicy: security.LoadPolicyFile(security.PolicyPath())})
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, "the configuration could not be loaded: "+err.Error(), nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"project": id, "values": eff.Values, "warnings": eff.Warnings})
}
