package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// ProofPending returns, sorted, the files among paths whose compiler proof is
// outdated: a cached compiler index covers the file's project, and the content
// hash that index recorded for the file is not the hash the run holds now (the
// file was edited, or is new, since the index was built).
//
// It is derived, never stored: the sidecar beside each cached index records the
// hash of every file it was built from, so the mark clears by itself when
// `resolve` writes a new index (or the file is edited back), and cannot be left
// set by a crash. A repository with no cached index has no proof to be pending,
// so nothing is marked. The cost is a directory listing, one small read per
// sidecar and one query over paths.
func ProofPending(ctx context.Context, reg *registry.Registry, runID int64, root string, paths []string) ([]string, error) {
	if len(paths) == 0 || root == "" {
		return nil, nil
	}
	dir, err := CompilerCacheDir(root)
	if err != nil {
		return nil, nil
	}
	sidecars, err := filepath.Glob(filepath.Join(dir, "*.key"))
	if err != nil || len(sidecars) == 0 {
		return nil, nil
	}
	stamps, err := reg.FileStampsAmong(ctx, runID, paths)
	if err != nil {
		return nil, err
	}
	pending := map[string]bool{}
	for _, sc := range sidecars {
		rec, ok := readSidecar(sc)
		if !ok || rec.Files == nil || rec.Language == "" {
			continue
		}
		family := languageFamily(indexer.Language(rec.Language))
		prefix := ""
		if rec.Dir != "." && rec.Dir != "" {
			prefix = rec.Dir + "/"
		}
		for p, st := range stamps {
			if !family[st.Language] || (prefix != "" && !strings.HasPrefix(p, prefix)) {
				continue
			}
			if rec.Files[p] != st.ContentHash {
				pending[p] = true
			}
		}
	}
	out := make([]string, 0, len(pending))
	for p := range pending {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}
