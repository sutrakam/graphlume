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

// svelteStandIn writes the stand-in tsconfig for a Svelte project that has
// no tsconfig.json of its own, and returns its directory. Such a project's
// jsconfig.json, when it has one, extends what `svelte-kit sync` generates,
// which a checkout does not have, and the tsconfig scip-typescript infers
// knows nothing of SvelteKit's $lib, through which components import each
// other. dir carries the workspace stand-in's suffix, so a run that fails on
// it is retried with the inferred tsconfig (fallbackCommand).
func svelteStandIn(projectDir, repoRoot, dir string) (string, bool) {
	if !hasSvelteConfig(projectDir) {
		return "", false
	}
	if err := writeStandInTsconfig(dir, projectDir, repoRoot); err != nil {
		return "", false
	}
	return dir, true
}
