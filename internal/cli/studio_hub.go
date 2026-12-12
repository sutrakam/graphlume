package cli

import (
	"net/http"

	"github.com/satyendrakumarsingh/graphlume/internal/studio"
)

func init() { hubStudio = withStudio }

// withStudio gives a hub project's runtime a second face: paths under /studio/
// are Studio (read-only, over the same cached API), everything else is the API
// as before. The hub serves it at /p/<id>/studio/ behind the hub's session, so
// Studio shares the token, the cookie, the 409 answers and the runtime pool.
// Studio stays an in-tree package; it is not part of the public export.
func withStudio(api http.Handler, version string) http.Handler {
	st := http.StripPrefix("/studio", studio.Handler(api, studio.Options{Version: version}))
	mux := http.NewServeMux()
	mux.Handle("/studio/", st)
	mux.Handle("/", api)
	return mux
}
