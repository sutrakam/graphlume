package pipeline

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"time"

	acqfs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/internal/resolve/scipimport"
)

// CompilerRestoreOutcome is what RestoreCompilerProof did.
type CompilerRestoreOutcome struct {
	// Projects is how many cached indexes were read again.
	Projects int
	// Restored is the edges put back from the cached index (new or upgraded
	// from heuristic); the incremental pass then lowers them (LowerEdited).
	Restored int
	// Stale is the files of those projects that are no longer what the index
	// was built from. An edge put back into one is written exact, whichever
	// pass changed the file, so the caller lowers those too
	// (registry.LowerRestored) and not only the files it changed itself. Exact
	// is the edges of these files that were exact before the restore.
	Stale []string
	Exact map[int64]bool
	// Discarded is the cached indexes removed unread because their SHA-256
	// is not the one their sidecar records.
	Discarded int
	// Elapsed is the wall time of the whole step.
	Elapsed time.Duration
	// Err is the first failure; the step is best effort and never stops a refresh.
	Err error
}

// RestoreCompilerProof puts back the compiler-proven edges an incremental
// refresh deleted, from the indexes `resolve` cached, without running an
// indexer.
//
// THE LOSS. Replacing a changed file deletes its symbols and with them every
// edge into them, including the exact edges from files that did not change. The
// heuristic resolver then binds those references again at high or medium, so a
// call the compiler had proven stops being proven until the next `resolve`,
// which runs the indexer for minutes. Go does not have this problem (the type
// check is re-run in process); SCIP indexes do, and `watch` and `serve`'s
// per-request check never run `resolve`.
//
// Engine v2 replaces a file in place (registry.WithStableIdentity): a
// definition keeps its row and id, and the proven edges into it from
// unchanged files stay. The loss is then confined to definitions that were
// deleted, created or re-signed, and Incremental hands this repair only the
// files where that happened; after a body edit it is given none and reads no
// index. The call is kept for those files and for engine v1.
//
// THE REPAIR. For each project with a cached index, the index is read again and
// an edge is written when its source is in a document that still describes its
// file and its target is a definition in a document that does not (the files
// the refresh replaced). Everything about a document of a changed file except
// its definitions is ignored, because its line numbers describe the file as it
// was.
//
// WHAT IT CLAIMS. The cached index proved the call before the target's file
// was edited, so the edge it puts back is the compiler's but not exact: the
// pass that called it lowers every compiler edge into or out of a file it
// changed (registry.LowerEdited), and each one put back into a file an
// earlier pass changed (registry.LowerRestored), to high, with the reason, and the next
// `resolve` proves it again or retracts it. The repair keeps the relationship
// and its provenance; it does not claim a proof of the edited code.
//
// STALENESS is decided by content hash, never by time. The sidecar written
// beside each index records the hash of every file the index was built from
// (cacheSidecar.Files); a document is fresh when the registry's current hash of
// that file is the same. A file edited and edited back is fresh again, which a
// modification time would call stale. An index with no recorded hashes (written
// before they were) is not used until the next `resolve` records them: the
// answer then stays heuristic, never wrong.
//
// It runs only when a file of a project's language under its directory was
// modified, so an edit to a README or to another language costs a directory
// listing. When it runs, the cost is the importer's fixed work on the run's
// tables plus two reads of the project's index. The fixed part, measured on a
// copy of this repository's own index (1,187 files, 14,607 symbols, 91,482
// parsed call sites, a one-document index): 0.8 to 1.1 s, of which reading the
// symbols is 0.18 s, the parser's call sites 0.5 s and marking the compiler's
// resolutions 0.35 s. That is paid once per project, not per file, and `serve`
// already spaces its checks by ten times their own duration. Reading the index
// is bounded by its size at the ingester's streaming rate (see
// internal/resolve/scip bench_test.go); the vscode index of 1.4 MB in this
// repository's cache is the largest one on this machine.
//
// It takes the same lock as RunCompilerIndexers: an index being rewritten is
// never read, and when a pass holds the lock the repair is skipped, because
// that pass is about to import a current index anyway.
func RestoreCompilerProof(ctx context.Context, reg *registry.Registry, runID int64, root string, changes []FileChange) CompilerRestoreOutcome {
	modified := map[string]struct{}{}
	for _, ch := range changes {
		if ch.Kind == ChangeModified {
			modified[ch.Path] = struct{}{}
		}
	}
	if len(modified) == 0 {
		return CompilerRestoreOutcome{}
	}
	return restoreProof(ctx, reg, runID, root, modified)
}

// RestoreRebuiltProof puts back into a rebuilt run, bound and not yet
// published, what the indexes `resolve` cached prove about the files that are
// still what they read, without running an indexer. A rebuild starts from no
// edges, and the watcher rebuilds by itself after a large change or an upgrade:
// until somebody ran `resolve`, a repository whose compiler had proven 200,000
// calls answered from guesses.
//
// The edges of a file edited since are left to the resolver, and an edge into
// one is lowered from exact, both as after an update. The files read are on
// record as compiler-indexed again. What needs every index of a full pass to
// say (that a reference leaves the repository) is written only when each cached
// index was read whole, and withdrawing what no index proved is left to
// `resolve`.
func RestoreRebuiltProof(ctx context.Context, reg *registry.Registry, runID int64, root string) CompilerRestoreOutcome {
	return restoreProof(ctx, reg, runID, root, nil)
}

// restoreProof is RestoreCompilerProof for the modified files, or
// RestoreRebuiltProof when modified is nil.
func restoreProof(ctx context.Context, reg *registry.Registry, runID int64, root string, modified map[string]struct{}) (out CompilerRestoreOutcome) {
	start := time.Now()
	defer func() { out.Elapsed = time.Since(start) }()
	rebuilt := modified == nil
	if root == "" {
		return out
	}
	dir, err := CompilerCacheDir(root)
	if err != nil {
		return out
	}
	sidecars := sidecarFiles(dir)
	if len(sidecars) == 0 {
		return out
	}

	files, err := reg.Files(ctx, runID)
	if err != nil {
		out.Err = err
		return out
	}
	current := make(map[string]string, len(files))
	langOf := make(map[string]string, len(files))
	for _, f := range files {
		current[f.Path] = f.ContentHash
		langOf[f.Path] = f.Language
	}

	var todo []cacheSidecar
	for _, sc := range sidecars {
		rec, ok := readSidecar(sc)
		if !ok || rec.Files == nil || rec.Language == "" {
			continue
		}
		family := languageFamily(indexer.Language(rec.Language))
		if len(rec.Family) > 0 {
			family = map[string]bool{}
			for _, l := range rec.Family {
				family[l] = true
			}
		}
		if rebuilt {
			for p, h := range rec.Files {
				if current[p] == h {
					todo = append(todo, rec)
					break
				}
			}
			continue
		}
		prefix := ""
		if rec.Dir != "." && rec.Dir != "" {
			prefix = rec.Dir + "/"
		}
		for p := range modified {
			if family[langOf[p]] && (prefix == "" || strings.HasPrefix(p, prefix)) {
				todo = append(todo, rec)
				break
			}
		}
	}
	if len(todo) == 0 {
		return out
	}

	passLock, err := acqfs.TryLock(filepath.Join(dir, "pass.lock"))
	if err != nil {
		if !errors.Is(err, acqfs.ErrLocked) {
			out.Err = err
		}
		return out
	}
	defer func() { _ = passLock.Unlock() }()
	// Past this point the repair may write the run's edges in place. Moving
	// the mutation sequence here, failed or not, does not depend on the caller
	// doing it: readers holding a CSR snapshot or hub limits reload on it.
	defer reg.MarkMutated(ctx, runID)

	for _, rec := range todo {
		for p, h := range rec.Files {
			if cur, here := current[p]; here && cur != h {
				out.Stale = append(out.Stale, p)
			}
		}
	}
	if out.Exact, err = reg.ExactAt(ctx, runID, out.Stale); err != nil {
		out.Err, out.Stale = err, nil
		return out
	}

	// One table read for every project, as resolve shares them.
	shared := &scipimport.SharedTables{}
	marks := &scipimport.MarkScope{}
	proof := scipimport.NewProof()
	for _, own := range ownPackages(root, files) {
		proof.AddOwn(own[0], own[1])
	}
	for _, rec := range todo {
		if err := ctx.Err(); err != nil {
			out.Err = err
			return out
		}
		proj := indexer.Project{Language: indexer.Language(rec.Language), Dir: rec.Dir}
		path := indexPath(dir, proj)
		// The index must still be the file the sidecar describes: its size
		// and, when the sidecar records one, its SHA-256. The key is not
		// compared: it is expected to differ now, which is why this runs.
		switch state, digest := checkIndexFile(path, rec); state {
		case indexAbsent:
			continue
		case indexTampered:
			removeCachedIndex(dir, proj)
			out.Discarded++
			slog.Warn("discarded a cached compiler index whose SHA-256 is not the one its sidecar records; it was changed after it was written and is not read, and the next 'graphlume resolve' runs the indexer again",
				"index", path, "recorded", rec.SHA256, "found", digest)
			continue
		case indexUnverified:
			// Written before sidecars recorded digests: read on size as
			// before, and recorded now (the pass lock is held).
			_ = stampIndexDigest(sidecarPath(dir, proj), rec, digest)
		}
		recorded := rec.Files
		impOpts := scip.Options{RepoRoot: root, MaxBytes: scip.DefaultMaxBytes}
		if rec.Dir != "" && rec.Dir != "." {
			impOpts.PathPrefix = rec.Dir
		}
		res, err := scipimport.NewImporter(reg, runID, impOpts).ShareTables(shared).ShareMarkScope(marks).Collect(proof).Restore(ctx, path, scipimport.RestoreSpec{
			Fresh: func(p string) bool {
				h, ok := recorded[p]
				cur, here := current[p]
				return ok && here && h == cur
			},
			All: rebuilt,
		})
		if err != nil {
			if out.Err == nil {
				out.Err = err
			}
			continue
		}
		out.Projects++
		out.Restored += res.Edges.Inserted + res.Edges.Upgraded
	}
	if out.Projects > 0 && rebuilt {
		if err := applyRebuiltProof(ctx, reg, runID, proof, len(out.Stale) == 0 && out.Projects == len(sidecars)); err != nil && out.Err == nil {
			out.Err = err
		}
		if _, err := reg.LowerRestored(ctx, runID, out.Stale, out.Exact); err != nil && out.Err == nil {
			out.Err = err
		}
	}
	if out.Projects > 0 {
		// The same two steps resolve takes after an import: a heuristic call the
		// compiler's edge contradicts goes, and its reference moves to the
		// proven target.
		if _, _, err := reg.WithdrawContradictedCalls(ctx, runID); err != nil && out.Err == nil {
			out.Err = err
		}
	}
	return out
}

// applyRebuiltProof records what files the cached indexes read and, when they
// are whole, what they resolved outside the repository.
func applyRebuiltProof(ctx context.Context, reg *registry.Registry, runID int64, proof *scipimport.Proof, whole bool) error {
	if whole {
		_, _, err := proof.Apply(ctx, reg, runID)
		return err
	}
	paths := make([]string, 0)
	for p := range proof.Covered() {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	_, err := proof.ApplyScoped(ctx, reg, runID, paths)
	return err
}
