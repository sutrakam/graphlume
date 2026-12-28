package pipeline

import (
	"context"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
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
		literal   bool // every mount of the file names it as a string
		found     bool
	}
	byFile := map[string]pick{}
	visiting := map[string]bool{}
	var prefixOf func(file string) (string, bool)
	prefixOf = func(file string) (string, bool) {
		if p, ok := byFile[file]; ok {
			return p.prefix, !p.ambiguous && p.prefix != ""
		}
		var got pick
		seen := false
		for _, m := range mounts {
			if !m.PHPMountCovers(file) || m.From == file {
				continue
			}
			if m.From != "" && !visiting[file] {
				// A routes file loaded by another is served below what loads
				// that one.
				visiting[file] = true
				above, ok := prefixOf(m.From)
				delete(visiting, file)
				if ok {
					m.Prefix = api.JoinRoutePath(above, m.Prefix)
				}
				got.ambiguous = got.ambiguous || byFile[m.From].ambiguous
				m.Literal = m.Literal && (byFile[m.From].literal || !api.IsLaravelAPIRoutesFile(file))
			}
			switch {
			case !seen:
				got.prefix, got.literal, seen = m.Prefix, m.Literal, true
			case strings.Trim(m.Prefix, "/") != strings.Trim(got.prefix, "/"):
				got.ambiguous = true
			default:
				got.literal = got.literal && m.Literal
			}
		}
		if got.ambiguous {
			st.Ambiguous++
		}
		if got.found = seen; !seen && api.IsLaravelAPIRoutesFile(file) {
			// The framework serves this file under a prefix its loader
			// chooses, /api unless told otherwise. With no loader in the
			// index the prefix is not known, which is not the same as none.
			got.prefix = api.UnreadPart
		}
		byFile[file] = got
		return got.prefix, !got.ambiguous && got.prefix != ""
	}

	// routes/api.php is medium because the prefix is chosen elsewhere; a
	// mount that names the file as a string states it, so its routes are as
	// sure as any other route file's. Recomputed every run, so a removed
	// mount takes the raise back.
	literalMount := func(file string) bool {
		if _, ok := prefixOf(file); !ok {
			return false
		}
		return byFile[file].literal
	}
	notes := newMountNotes(ctx, reg, runID)
	consts := newRouteConsts(ctx, reg, runID)
	renames := map[int64]string{}
	for _, e := range endpoints {
		if api.IsLaravelAPIRoutesFile(e.Path) && !analyze.IsDerivedEndpointFQN(e.FQN) && e.Confidence.Valid() {
			want := model.ConfidenceMedium
			if literalMount(e.Path) {
				want = model.ConfidenceHigh
			}
			if (e.Confidence == model.ConfidenceMedium || e.Confidence == model.ConfidenceHigh) && e.Confidence != want {
				notes.confs[e.ID] = want
			}
		}
		if analyze.IsDerivedEndpointFQN(e.FQN) {
			continue
		}
		route, ok := consts.route(e)
		if !ok {
			continue
		}
		raw := route.sig
		want := raw
		if prefix, ok := prefixOf(e.Path); ok {
			want = underPrefix(raw, prefix)
		}
		note := mountNote(raw, want, byFile[e.Path].ambiguous)
		if note == api.UnreadMountDoc && !byFile[e.Path].found {
			note = api.UnfoundLoaderDoc
		}
		notes.set(e, route, note)
		if want != e.Name {
			renames[e.ID] = want
		}
	}
	st.Renamed = len(renames)
	if err := notes.write(); err != nil {
		return st, err
	}
	return st, reg.RenameEndpoints(ctx, renames)
}
