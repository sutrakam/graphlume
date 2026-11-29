package indexer

import "path/filepath"

// svelteConfigNames make a directory a Svelte project. Checked by name only,
// like every marker: a svelte.config.js is program text and is never opened.
var svelteConfigNames = []string{"svelte.config.js", "svelte.config.mjs", "svelte.config.cjs", "svelte.config.ts"}

// hasSvelteConfig reports whether dir holds a Svelte config file.
func hasSvelteConfig(dir string) bool {
	for _, n := range svelteConfigNames {
		if isRegularFile(filepath.Join(dir, n)) {
			return true
		}
	}
	return false
}

// svelteProjects lists the TypeScript steps that can run (not excluded, not
// blocked, no toolchain missing) whose directory has a Svelte config: the
// projects whose components svelte2tsx turns into TypeScript.
func svelteProjects(repoRoot string, steps []Step) []string {
	var out []string
	for _, s := range steps {
		if s.Project.Language != LangTypeScript || s.Excluded || s.Blocked || len(s.MissingTools) > 0 {
			continue
		}
		if hasSvelteConfig(filepath.Join(repoRoot, filepath.FromSlash(s.Project.Dir))) {
			out = append(out, s.Project.Dir)
		}
	}
	return out
}
