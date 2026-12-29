package fs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/sutrakam/graphlume/internal/proofcache"
)

// StagedFiles is what a compiler pass has written into the tree for the
// indexers to read (a .vue.ts mirror beside each component), by repo-relative
// slash path, with the content hash of each. None of it is the repository's.
type StagedFiles map[string]string

// Is reports whether the file at rel, whose content hash is hash, is one
// GraphLume staged. A file at a staged path with any other content is the
// user's.
func (s StagedFiles) Is(rel, hash string) bool {
	want, ok := s[rel]
	return ok && want == hash
}

// StagedFiles reads the ledger of the compiler pass running in this
// repository, or of one that died. It is nil when there is none, which is
// nearly always. A file the ledger has no digest for is not listed: it cannot
// be told from the user's own.
func (w *Walker) StagedFiles() StagedFiles {
	dir, err := proofcache.Dir(w.root)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, proofcache.StagingLedger)) //nolint:gosec // G304: GraphLume's own ledger, in its cache directory
	if err != nil {
		return nil
	}
	var entries []proofcache.StagedFile
	if json.Unmarshal(raw, &entries) != nil {
		return nil
	}
	out := make(StagedFiles, len(entries))
	resolved := map[string]string{} // directory as recorded to its real path
	for _, e := range entries {
		if e.SHA256 == "" || !filepath.IsAbs(e.Path) {
			continue
		}
		// The pass may have been given the root by another name for it
		// (/tmp for /private/tmp); w.root is resolved.
		recorded := filepath.Dir(e.Path)
		parent, ok := resolved[recorded]
		if !ok {
			if parent, err = filepath.EvalSymlinks(recorded); err != nil {
				parent = recorded
			}
			resolved[recorded] = parent
		}
		p := filepath.Join(parent, filepath.Base(e.Path))
		if !withinRoot(w.root, p) {
			continue
		}
		if rel, err := filepath.Rel(w.root, p); err == nil {
			out[filepath.ToSlash(rel)] = e.SHA256
		}
	}
	return out
}

// isStaged reports whether d is one of the staged files. A walk that defers
// hashing has no hash for d, so the few files at a staged path are read here.
func (st *walkState) isStaged(staged StagedFiles, d *Discovered) bool {
	if _, ok := staged[d.Path]; !ok || d.Skipped {
		return false
	}
	hash := d.ContentHash
	if hash == "" {
		sum, binary, err := hashFileHead(st.root, d.Path, st.w.maxFileSize, nil)
		if err != nil || binary {
			return false
		}
		hash = sum
	}
	return staged.Is(d.Path, hash)
}

// dropStaged removes the staged files from what the walk found. The ledger is
// read again: a pass can start staging after the walk began, and one that was
// staging then can have cleaned up since, so either reading alone can miss.
func (st *walkState) dropStaged() {
	after := st.w.StagedFiles()
	if len(st.staged) == 0 && len(after) == 0 {
		return
	}
	st.out = slices.DeleteFunc(st.out, func(d Discovered) bool {
		return st.isStaged(st.staged, &d) || st.isStaged(after, &d)
	})
}
