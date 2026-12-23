package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/enrich"
	"github.com/sutrakam/graphlume/internal/registry"
)

// unseenClause says why an empty relationship answer may be empty because of
// the index rather than the code: a pass that has not finished, an index
// behind HEAD, or files it did not parse. lead opens the answer INCOMPLETE
// with it, so a zero is never handed over bare while the index is blind to
// part of the repository.
//
// It is said of EMPTY answers only. Rows the index does hold are graded by
// their own evidence (the pending, stale and capture clauses name the files of
// an answer that are mid-update or changed); an empty answer has no files to
// name, and every unfinished part of the index could be where its rows are.
//
// It is not stacked on an answer that already opens UNKNOWN, UNRELIABLE or
// UNVERIFIED: those already say not to act on it.
func (s *Server) unseenClause(ctx context.Context, r *Response) string {
	if s.at != nil || r.IndexRevision == 0 || len(r.Items) > 0 {
		return ""
	}
	// An answer with no reliability grade (a name not found, a lookup with
	// no rows) is still an empty answer: while the index is behind, what it
	// did not find may be what was just written. It is told only that the
	// index is behind the code (an update part way, an index behind HEAD or
	// the working tree, files edited and not re-indexed): compiler proof and
	// resolution do not decide whether a definition is found, and which
	// unparsed files could hold it depends on a language it does not have.
	graded := r.Reliability != nil
	language := ""
	if graded {
		if lvl := r.Reliability.Level; lvl != ReliabilityGood && lvl != ReliabilityIncomplete {
			return ""
		}
		language = r.Reliability.language
	}
	var parts []string
	if root := s.deps.Config.RepoRoot; graded && root != "" {
		if st, ok := enrich.Load(filepath.Join(root, ".graphlume")); ok && st.Running() {
			done, total := st.Done()
			parts = append(parts, fmt.Sprintf("compiler indexers are still running in the background (%d of %d done), "+
				"so what they prove is not listed yet", done, total))
		}
	}
	if s.deps.Registry != nil {
		f := s.factsFor(ctx, r.IndexRevision)
		if f.pendingErr == nil && f.pendingN > 0 {
			parts = append(parts, fmt.Sprintf("an update of the index is part way through (%d changed file(s) not applied yet)", f.pendingN))
		}
		if graded && f.queueLoaded && (f.queue.Files > 0 || f.queue.TypesOwed) {
			parts = append(parts, fmt.Sprintf("resolution has not finished (%d file(s) still queued)", f.queue.Files))
		}
	}
	if p := r.Provenance; p != nil && p.Freshness == FreshnessStale && len(p.ChangedFiles) > 0 {
		parts = append(parts, fmt.Sprintf("%d file(s) on disk differ from the index (such as %s), so their changes are not in it",
			p.ChangedOnDisk, p.ChangedFiles[0]))
	}
	if p := r.Provenance; p != nil && (p.Freshness == FreshnessBehind || p.Freshness == FreshnessDiverged) {
		if p.BuiltAtSHA != "" && p.HeadSHA != "" && p.BuiltAtSHA != p.HeadSHA {
			parts = append(parts, fmt.Sprintf("the index was built from %s and HEAD is now %s, so later changes are not in it",
				shortSHA(p.BuiltAtSHA), shortSHA(p.HeadSHA)))
		} else {
			parts = append(parts, "the index is behind the working tree, so recent changes are not in it")
		}
	}
	if clause := s.editedSinceIndexed(ctx, r.IndexRevision, language); clause != "" {
		parts = append(parts, clause)
	}
	if graded && s.deps.Registry != nil {
		if files, err := s.deps.Registry.UnparsedFiles(ctx, r.IndexRevision); err == nil {
			if n, example := couldHoldAnswer(files, language); n > 0 {
				parts = append(parts, fmt.Sprintf("%d file(s) were not parsed (over the size limit or stopped by a parse limit, such as %s), "+
					"so what they call is not seen", n, example))
			}
		}
	}
	return strings.Join(parts, "; ")
}

// editedBudget bounds the git status editedSinceIndexed asks for. It runs
// only before an empty answer, and a status that runs out of it is reported
// as a check that did not finish, so it is set for a loaded machine.
const editedBudget = 5 * time.Second

// editedSinceIndexed says that indexed files were edited and not re-indexed,
// when an answer is about to be handed over as an empty one: HEAD has not
// moved, so the provenance check sees nothing, but the working tree has.
//
// It reuses the two cheap checks the repository already has. Git's own status
// (which its stat cache keeps fast) names the files that differ from HEAD,
// and of those only the indexed ones of a language that could hold the
// answer are hashed, inside answerFreshness's budget, against the hash the
// index stored: an edit the index already took in is not reported. No tree is
// walked. Under serve the edit check re-indexes changed files before the call
// (refresh.go), so this runs only when that check did not run or did not
// catch up.
func (s *Server) editedSinceIndexed(ctx context.Context, runID int64, language string) string {
	root := s.deps.Config.RepoRoot
	if root == "" || s.deps.Registry == nil {
		return ""
	}
	if o, ok := refreshFrom(ctx); ok && !indexMayBeBehind(o) {
		return ""
	}
	if d, ok := diskFrom(ctx); ok && d.Compared {
		// The call compared the files on disk with the index: the
		// provenance names what differs, and no git process is needed.
		return ""
	}
	gctx, cancel := context.WithTimeout(ctx, editedBudget)
	defer cancel()
	changed, err := acquiregit.ChangedFiles(gctx, root)
	if err != nil {
		// A status that ran out of its budget is a check that did not
		// finish, not a clean tree: the answer must not read as complete.
		return editedClause(gctx.Err() != nil && ctx.Err() == nil, answerFreshness{})
	}
	if len(changed) == 0 {
		return ""
	}
	stamps, err := s.deps.Registry.FileStampsAmong(ctx, runID, changed)
	if err != nil || len(stamps) == 0 {
		return ""
	}
	family := lexicalFamilyOf(language)
	var files []answerFile
	for _, p := range changed {
		st, ok := stamps[p]
		if !ok || st.ContentHash == "" {
			continue
		}
		if language != "" && st.Language != language && !family[st.Language] {
			continue
		}
		files = append(files, answerFile{Path: p, Hash: st.ContentHash})
	}
	return editedClause(false, checkAnswerFreshness(ctx, root, files, answerFreshLimits{}))
}

// editedUnchecked is the clause for a check that could not finish: git status
// ran out of its budget, or files git names as changed were not hashed.
const editedUnchecked = "whether indexed files were edited since they were indexed could not be checked in time, " +
	"so recent changes may not be in it"

// editedClause words what editedSinceIndexed found. Files it never looked at
// are never called stale, and never called unchanged either.
func editedClause(statusTimedOut bool, fresh answerFreshness) string {
	if len(fresh.Stale) > 0 {
		return fmt.Sprintf("%d indexed file(s) were edited and not re-indexed (such as %s), so their changes are not in it",
			len(fresh.Stale), fresh.Stale[0])
	}
	if statusTimedOut || fresh.Unchecked > 0 {
		return editedUnchecked
	}
	return ""
}

// couldHoldAnswer counts the unparsed files that could hold a row of an answer
// about a symbol of the given language, and names the largest. A file can when
// it is of that language or of one its compiler indexer reads with it (Java,
// Kotlin and Scala; the TypeScript family; C and C++): a minified JavaScript
// bundle cannot hold a caller of a Go function, and warning about it on every
// empty Go answer is noise. With the language unknown every file counts.
func couldHoldAnswer(files []registry.UnparsedFile, language string) (int, string) {
	family := lexicalFamilyOf(language)
	n, example := 0, ""
	for _, f := range files {
		if language != "" && f.Language != language && !family[f.Language] {
			continue
		}
		if n == 0 {
			example = f.Path
		}
		n++
	}
	return n, example
}
