package pipeline

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sutrakam/graphlume/internal/indexer"
)

var vueScriptBlock = regexp.MustCompile(`(?is)<script((?:"[^"]*"|'[^']*'|[^>"'])*)>(.*?)</script>`)

// transformVueToTS extracts the script blocks from a Vue Single File Component (.vue),
// replacing template and markup with whitespace while preserving the exact line numbers
// and byte offsets of the script contents so that compiler indexers (scip-typescript)
// generate occurrences and definitions that align 1:1 with the original .vue file coordinates.
func transformVueToTS(src []byte) ([]byte, bool) {
	matches := vueScriptBlock.FindAllSubmatchIndex(src, -1)
	if len(matches) == 0 {
		return nil, false
	}

	out := make([]byte, len(src))
	copy(out, src)

	lastEnd := 0
	for _, m := range matches {
		fullStart, fullEnd := m[0], m[1]
		scriptBodyStart, scriptBodyEnd := m[4], m[5]

		// Mask everything between previous script and this script tag
		maskNonScript(out[lastEnd:fullStart])

		// Mask the <script ...> open tag itself (from fullStart to scriptBodyStart)
		maskNonScript(out[fullStart:scriptBodyStart])

		// Mask </script> close tag (from scriptBodyEnd to fullEnd)
		maskNonScript(out[scriptBodyEnd:fullEnd])

		lastEnd = fullEnd
	}
	// Mask any trailing template or style after the last script
	if lastEnd < len(out) {
		maskNonScript(out[lastEnd:])
	}

	return out, true
}

func maskNonScript(b []byte) {
	for i := range b {
		if b[i] != '\n' && b[i] != '\r' {
			b[i] = ' '
		}
	}
}

// stageVueMirrors writes temporary .vue.ts mirror files alongside .vue files in
// TypeScript projects before running scip-typescript, enabling compiler ground truth
// for Vue Single File Components. Returns the list of created mirror paths for cleanup.
func stageVueMirrors(root string, projects []indexer.Project) []string {
	return stageSFCMirrors(root, projects, ".vue")
}

// stageSFCMirrors writes temporary <file>.ts mirror files alongside single-file
// component files (such as .vue and .svelte) in TypeScript projects.
func stageSFCMirrors(root string, projects []indexer.Project, ext string) []string {
	var out []string
	for _, p := range projects {
		if p.Language != indexer.LangTypeScript {
			continue
		}
		projDir := filepath.Join(root, filepath.FromSlash(p.Dir))
		_ = filepath.WalkDir(projDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // unreadable file/dir is skipped in staging
			}
			if d.IsDir() {
				name := d.Name()
				if name == "node_modules" || name == ".nuxt" || name == ".svelte-kit" || name == ".output" || name == ".git" || name == "dist" || name == "build" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ext) {
				return nil
			}
			// Only a regular file inside the root: a linked-in component is
			// not the repository's, and a FIFO would block the enricher.
			var src []byte
			rel, err := filepath.Rel(root, path)
			if err == nil {
				src, err = readRegular(root, filepath.ToSlash(rel), 0)
			}
			if err != nil || len(src) == 0 {
				return nil //nolint:nilerr // unreadable SFC file is skipped in staging
			}
			tsSrc, ok := transformVueToTS(src)
			if !ok {
				return nil
			}
			// O_EXCL: a file already at this path is the user's, never ours
			// to overwrite (and never ours to remove afterwards).
			mirrorPath := path + ".ts"
			w, err := os.OpenFile(mirrorPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // staging SFC mirrors in project dir
			if err != nil {
				return nil //nolint:nilerr // exists or unwritable: skipped, not overwritten
			}
			_, werr := w.Write(tsSrc)
			if cerr := w.Close(); werr != nil || cerr != nil {
				_ = os.Remove(mirrorPath) //nolint:gosec // G122: the mirror this callback just created with O_EXCL
				return nil                //nolint:nilerr // a mirror that could not be written is skipped, not fatal
			}
			out = append(out, mirrorPath)
			return nil
		})
	}
	return out
}

// stageVueShadow is stageSFCMirrors for vue_mirrors: shadow: each mirror is
// written under <project>/.graphlume/shadow at the component's relative
// path, never beside the component. Returns every file written (the marker
// included), for the ledger and for cleanup.
//
// Everything is written through an os.Root at the repository root: the shadow
// directory's names are fixed, so a repository can carry a link at any of them,
// and a link that leads out of the repository is not followed.
func stageVueShadow(root string, projects []indexer.Project) []string {
	repo, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer func() { _ = repo.Close() }()
	// create writes one new file; one that is already there is not ours to
	// overwrite.
	create := func(path string, content []byte) bool {
		rel, err := filepath.Rel(root, path)
		if err != nil || repo.MkdirAll(filepath.Dir(rel), 0o750) != nil {
			return false
		}
		return writeExclusive(repo, filepath.ToSlash(rel), content)
	}
	var out []string
	for _, p := range projects {
		if p.Language != indexer.LangTypeScript {
			continue
		}
		projDir := filepath.Join(root, filepath.FromSlash(p.Dir))
		shadow := filepath.Join(projDir, filepath.FromSlash(indexer.VueShadowDir))
		wrote := false
		_ = filepath.WalkDir(projDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // skipped in staging
			}
			if d.IsDir() {
				switch d.Name() {
				case "node_modules", ".nuxt", ".svelte-kit", ".output", ".git", "dist", "build", ".graphlume":
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".vue") {
				return nil
			}
			relRoot, err := filepath.Rel(root, path)
			if err != nil {
				return nil //nolint:nilerr // skipped
			}
			src, err := readRegular(root, filepath.ToSlash(relRoot), 0)
			if err != nil || len(src) == 0 {
				return nil //nolint:nilerr // skipped
			}
			tsSrc, ok := transformVueToTS(src)
			if !ok {
				return nil
			}
			relProj, _ := filepath.Rel(projDir, path)
			mirror := filepath.Join(shadow, relProj+".ts")
			if !create(mirror, tsSrc) {
				return nil
			}
			out = append(out, mirror)
			wrote = true
			return nil
		})
		if wrote {
			marker := filepath.Join(shadow, indexer.VueShadowMarker)
			if create(marker, nil) {
				out = append(out, marker)
			}
		}
	}
	return out
}

// pruneVueShadows removes the shadow directories of projects once their
// files are gone, bottom up, and only directories that are empty: a file
// GraphLume did not write keeps its directory.
func pruneVueShadows(root string, projects []indexer.Project) {
	for _, p := range projects {
		projDir := filepath.Join(root, filepath.FromSlash(p.Dir))
		shadow := filepath.Join(projDir, filepath.FromSlash(indexer.VueShadowDir))
		var dirs []string
		_ = filepath.WalkDir(shadow, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				dirs = append(dirs, path)
			}
			return nil
		})
		for i := len(dirs) - 1; i >= 0; i-- {
			_ = os.Remove(dirs[i]) // fails, harmlessly, when not empty
		}
		_ = os.Remove(filepath.Join(projDir, ".graphlume")) // only when now empty
	}
}
