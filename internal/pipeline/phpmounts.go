package pipeline

import (
	"context"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
)

// MountPHPRoutes gives each Laravel and Symfony route the prefix the file
// that loads it chooses: a Laravel service provider's
// `Route::prefix('api')->group(base_path('routes/api.php'))` or
// bootstrap/app.php's `withRouting(api: ...)`, and a Symfony
// config/routes.yaml import with `prefix:`.
//
// As in the Python and Go passes, the name is recomputed from the route's own
// path, kept in its FQN, every time, so a removed mount takes its prefix with
// it and running twice changes nothing. A routes file mounted under two
// different prefixes is served at both; one symbol cannot hold two paths, so
// its routes keep the path their file gives them and are counted.
func MountPHPRoutes(ctx context.Context, reg *registry.Registry, runID int64) (RouteMountStats, error) {
	var st RouteMountStats
	endpoints, err := reg.PHPEndpoints(ctx, runID)
	if err != nil || len(endpoints) == 0 {
		return st, err
	}
	files, err := reg.PHPMountFiles(ctx, runID)
	if err != nil {
		return st, err
	}
	var mounts []api.PHPRouteMount
	for _, f := range files {
		if api.IsPHPMountFile(f.Path) {
			mounts = append(mounts, api.PHPRouteMounts(f.Path, []byte(f.Content))...)
		}
	}
	st.Mounts = len(mounts)

	type pick struct {
		prefix    string
		ambiguous bool
	}
	byFile := map[string]pick{}
	prefixOf := func(file string) (string, bool) {
		if p, ok := byFile[file]; ok {
			return p.prefix, !p.ambiguous && p.prefix != ""
		}
		var got pick
		seen := false
		for _, m := range mounts {
			if !m.PHPMountCovers(file) {
				continue
			}
			switch {
			case !seen:
				got.prefix, seen = m.Prefix, true
			case strings.Trim(m.Prefix, "/") != strings.Trim(got.prefix, "/"):
				got.ambiguous = true
			}
		}
		if got.ambiguous {
			st.Ambiguous++
		}
		byFile[file] = got
		return got.prefix, !got.ambiguous && got.prefix != ""
	}

	renames := map[int64]string{}
	for _, e := range endpoints {
		if analyze.IsDerivedEndpointFQN(e.FQN) {
			continue
		}
		raw, ok := analyze.EndpointSignature(e.FQN, e.Path)
		if !ok {
			continue
		}
		want := raw
		if prefix, ok := prefixOf(e.Path); ok {
			if method, p, ok := strings.Cut(raw, " "); ok {
				want = method + " " + api.JoinRoutePath(prefix, p)
			}
		}
		if want != e.Name {
			renames[e.ID] = want
		}
	}
	st.Renamed = len(renames)
	return st, reg.RenameEndpoints(ctx, renames)
}
