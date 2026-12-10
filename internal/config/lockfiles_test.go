package config

import (
	"path"
	"strings"
	"testing"
)

// TestLockfilesExcluded: dependency lockfiles, minified or bundled assets and
// source maps carry no source a reader searches for, so the default excludes
// keep them out of the index.
func TestLockfilesExcluded(t *testing.T) {
	excludes := Defaults().Exclude
	for _, name := range []string{
		"package-lock.json",
		"pnpm-lock.yaml",
		"yarn.lock",
		"site/app.min.css",
		"public/app.css.map",
		"web/app.bundle.js",
	} {
		if !defaultExcludeMatchesBase(excludes, name) {
			t.Errorf("default excludes do not exclude %q; excludes = %v", name, excludes)
		}
	}
}

// defaultExcludeMatchesBase reports whether one of the any-depth patterns
// ("**/<glob>") matches the base name of p.
func defaultExcludeMatchesBase(excludes []string, p string) bool {
	base := path.Base(p)
	for _, e := range excludes {
		g, ok := strings.CutPrefix(e, "**/")
		if !ok || strings.Contains(g, "/") {
			continue
		}
		if ok, _ := path.Match(g, base); ok {
			return true
		}
	}
	return false
}
