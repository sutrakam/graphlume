package git

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sibling worktrees: other checkouts of the same repository (`git worktree
// add`), where another agent or person may be editing the files this one is
// about to change. The check is an advisory read with two short deadlines,
// and it fails open: anything that does not answer in time is reported as
// not checked, never as "no overlap", and never holds up the answer it is
// attached to.
//
// Only the git binary is used, through readOnlyGit, so no repository-
// configured program runs and GIT_OPTIONAL_LOCKS=0 keeps `git diff` from
// refreshing a sibling's index file. Nothing is written under .git and no
// process outlives the call.

const (
	// SiblingListDeadline bounds `git worktree list`, which reads the HEAD of
	// every worktree: 50 of them on a busy machine take 200 ms, and a shorter
	// limit left the check out every time there. It is only waited for in full
	// when git hangs.
	SiblingListDeadline = time.Second
	// siblingRootsDeadline bounds the same listing for SiblingRoots, whose
	// caller asks once and otherwise builds an index from nothing: a busy
	// machine must not cost it that.
	siblingRootsDeadline = 10 * time.Second
	// SiblingDiffDeadline is the one deadline every sibling's diff shares;
	// the diffs run in parallel. As long as the listing's, for the same reason.
	SiblingDiffDeadline = time.Second
	// MaxSiblingWorktrees is how many siblings are diffed, the first in path
	// order. The rest are reported as not checked.
	MaxSiblingWorktrees = 10
)

// SiblingWorktree is another working tree of the same repository.
type SiblingWorktree struct {
	// Path is the sibling's root as git lists it.
	Path string `json:"path"`
	// Branch is the short branch name checked out there; "" when detached.
	Branch string `json:"branch,omitempty"`
	// Detached reports a detached HEAD; Head is then its commit.
	Detached bool   `json:"detached,omitempty"`
	Head     string `json:"head,omitempty"`
}

// Label names the sibling for a one-line advisory: its path and branch.
func (w SiblingWorktree) Label() string {
	switch {
	case w.Branch != "":
		return w.Path + " (branch " + w.Branch + ")"
	case w.Detached && len(w.Head) >= 12:
		return w.Path + " (detached HEAD at " + w.Head[:12] + ")"
	case w.Detached:
		return w.Path + " (detached HEAD)"
	}
	return w.Path
}

// SiblingOverlap is one file this worktree is concerned with that sibling
// worktrees also have uncommitted edits to.
type SiblingOverlap struct {
	// File is relative to the project root the check was run for.
	File     string            `json:"file"`
	Siblings []SiblingWorktree `json:"siblings"`
}

// Advisory is the overlap as one line.
func (o SiblingOverlap) Advisory() string {
	labels := make([]string, len(o.Siblings))
	for i, s := range o.Siblings {
		labels[i] = s.Label()
	}
	return o.File + " also has uncommitted edits in sibling worktree " + strings.Join(labels, "; ")
}

// SiblingEdits is what the sibling worktrees have uncommitted edits to. The
// zero value means there are no sibling worktrees.
type SiblingEdits struct {
	// Checked is how many sibling worktrees answered.
	Checked int
	// Skipped says why the check is incomplete: the listing failed or ran
	// out of time, or some siblings were not diffed (over the cap, no
	// answer in time, or unreadable). "" when every sibling was checked.
	Skipped string
	// Files maps a path relative to the project root to the siblings with
	// uncommitted edits to it, in sibling path order.
	Files map[string][]SiblingWorktree
}

// Overlap returns, for each of paths (relative to the project root) that a
// sibling has uncommitted edits to, the siblings that do, ordered by file.
// Duplicate paths are reported once.
func (e SiblingEdits) Overlap(paths []string) []SiblingOverlap {
	if len(e.Files) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(paths))
	var out []SiblingOverlap
	for _, p := range paths {
		p = normPath(p)
		if seen[p] {
			continue
		}
		seen[p] = true
		if sibs := e.Files[p]; len(sibs) > 0 {
			out = append(out, SiblingOverlap{File: p, Siblings: append([]SiblingWorktree(nil), sibs...)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out
}

// SiblingWorktreeEdits lists the other worktrees of root's repository and
// reads, in parallel, which files each has uncommitted (staged or unstaged)
// edits to, against its own HEAD. Untracked files are not read: finding them
// walks every directory, which the deadline cannot pay for.
//
// A repository with no linked worktrees costs a stat and no git process.
// The listing has SiblingListDeadline and the diffs share
// SiblingDiffDeadline, both within ctx. Bare and prunable (missing)
// entries are passed over; a sibling with a detached HEAD is diffed like
// any other.
func SiblingWorktreeEdits(ctx context.Context, root string) SiblingEdits {
	if !hasLinkedWorktrees(root) {
		return SiblingEdits{}
	}
	return siblingEdits(ctx, root, siblingLimits{
		list: SiblingListDeadline, diff: SiblingDiffDeadline, max: MaxSiblingWorktrees,
	}, readOnlyGit)
}

// siblingLimits are the check's deadlines and cap, a value so a test can
// shorten them.
type siblingLimits struct {
	list, diff time.Duration
	max        int
}

// gitRunner runs a read-only git command in a directory; readOnlyGit in
// production.
type gitRunner func(ctx context.Context, dir string, args ...string) ([]byte, error)

// hasLinkedWorktrees reports, from the file system alone, whether root's
// repository may have more than one working tree: root is in a linked
// worktree (.git is a file), or the main git directory holds a worktrees/
// entry.
func hasLinkedWorktrees(root string) bool {
	dir := root
	for {
		fi, err := os.Stat(filepath.Join(dir, ".git"))
		if err == nil {
			if !fi.IsDir() {
				return true
			}
			entries, err := os.ReadDir(filepath.Join(dir, ".git", "worktrees"))
			return err == nil && len(entries) > 0
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func siblingEdits(ctx context.Context, root string, lim siblingLimits, run gitRunner) SiblingEdits {
	listCtx, cancel := context.WithTimeout(ctx, lim.list)
	out, err := run(listCtx, root, "worktree", "list", "--porcelain", "-z")
	cancel()
	if err != nil {
		if listCtx.Err() != nil {
			return SiblingEdits{Skipped: fmt.Sprintf("listing worktrees did not finish within %s", lim.list)}
		}
		return SiblingEdits{Skipped: "listing worktrees failed: " + err.Error()}
	}

	self, prefix, siblings := classifyWorktrees(root, parseWorktreeList(out))
	if !self {
		// root is not inside any listed working tree (a bare repository, or
		// a directory git lists under another spelling): there is no "this
		// worktree" to compare the others with.
		return SiblingEdits{}
	}
	var notes []string
	if len(siblings) > lim.max {
		notes = append(notes, fmt.Sprintf("%d sibling worktree(s) beyond the first %d were not checked", len(siblings)-lim.max, lim.max))
		siblings = siblings[:lim.max]
	}

	type result struct {
		files []string
		err   error
	}
	results := make([]result, len(siblings))
	diffCtx, cancelDiff := context.WithTimeout(ctx, lim.diff)
	defer cancelDiff()
	var wg sync.WaitGroup
	for i, s := range siblings {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, err := run(diffCtx, s.Path, "diff", "--name-only", "-z", "--no-renames",
				"--no-ext-diff", "--no-textconv", "HEAD", "--")
			if err != nil {
				results[i].err = err
				return
			}
			for _, f := range bytes.Split(b, []byte{0}) {
				if len(f) > 0 {
					results[i].files = append(results[i].files, normPath(string(f)))
				}
			}
		}()
	}
	wg.Wait()

	edits := SiblingEdits{Files: map[string][]SiblingWorktree{}}
	late, failed := 0, 0
	var firstErr error
	for i, r := range results {
		switch {
		case r.err != nil && diffCtx.Err() != nil:
			late++
			continue
		case r.err != nil:
			failed++
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		edits.Checked++
		for _, f := range r.files {
			rel, ok := strings.CutPrefix(f, prefix)
			if !ok || rel == "" {
				continue
			}
			edits.Files[rel] = append(edits.Files[rel], siblings[i])
		}
	}
	if late > 0 {
		notes = append(notes, fmt.Sprintf("%d sibling worktree(s) did not answer within %s", late, lim.diff))
	}
	if failed > 0 {
		notes = append(notes, fmt.Sprintf("%d sibling worktree(s) could not be read (%v)", failed, firstErr))
	}
	edits.Skipped = strings.Join(notes, "; ")
	return edits
}

// SiblingRoots lists the directories that are, in the repository's other
// working trees, what root is in its own: their tops, or the same directory
// below them. Bare, missing and unlisted ones are left out, and a listing that
// fails or outlasts siblingRootsDeadline gives none.
func SiblingRoots(ctx context.Context, root string) []string {
	if !hasLinkedWorktrees(root) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, siblingRootsDeadline)
	defer cancel()
	out, err := readOnlyGit(ctx, root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil
	}
	self, prefix, siblings := classifyWorktrees(root, parseWorktreeList(out))
	if !self {
		return nil
	}
	roots := make([]string, 0, len(siblings))
	for _, s := range siblings {
		roots = append(roots, filepath.Join(s.Path, filepath.FromSlash(prefix)))
	}
	return roots
}

// worktreeEntry is one record of `git worktree list --porcelain -z`.
type worktreeEntry struct {
	SiblingWorktree
	bare, prunable bool
}

// parseWorktreeList parses `git worktree list --porcelain -z`: NUL-terminated
// attribute fields ("worktree <path>", "HEAD <sha>", "branch <ref>",
// "detached", "bare", "locked [<reason>]", "prunable [<reason>]"), with an
// empty field ending each record. Attributes it does not know are ignored.
func parseWorktreeList(out []byte) []worktreeEntry {
	var entries []worktreeEntry
	var cur *worktreeEntry
	for _, f := range bytes.Split(out, []byte{0}) {
		field := string(f)
		if field == "" {
			cur = nil
			continue
		}
		key, val, _ := strings.Cut(field, " ")
		if key == "worktree" {
			entries = append(entries, worktreeEntry{SiblingWorktree: SiblingWorktree{Path: filepath.Clean(filepath.FromSlash(val))}})
			cur = &entries[len(entries)-1]
			continue
		}
		if cur == nil {
			continue
		}
		switch key {
		case "HEAD":
			cur.Head = val
		case "branch":
			cur.Branch = strings.TrimPrefix(val, "refs/heads/")
		case "detached":
			cur.Detached = true
		case "bare":
			cur.bare = true
		case "prunable":
			cur.prunable = true
		}
	}
	return entries
}

// classifyWorktrees finds the listed working tree that contains root (the
// deepest, since worktrees can nest) and returns root's path below it as a
// slash-terminated prefix ("" at its top), with every other entry that has a
// working tree on disk, ordered by path.
func classifyWorktrees(root string, entries []worktreeEntry) (self bool, prefix string, siblings []SiblingWorktree) {
	rootReal := realPath(root)
	selfIdx, selfLen := -1, -1
	for i, e := range entries {
		if e.bare || e.prunable {
			continue
		}
		top := realPath(e.Path)
		rel, err := filepath.Rel(top, rootReal)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if len(top) > selfLen {
			selfIdx, selfLen = i, len(top)
			prefix = ""
			if rel != "." {
				prefix = filepath.ToSlash(rel) + "/"
			}
		}
	}
	if selfIdx < 0 {
		return false, "", nil
	}
	for i, e := range entries {
		if i == selfIdx || e.bare || e.prunable {
			continue
		}
		if fi, err := os.Stat(e.Path); err != nil || !fi.IsDir() {
			continue
		}
		siblings = append(siblings, e.SiblingWorktree)
	}
	sort.Slice(siblings, func(i, j int) bool { return siblings[i].Path < siblings[j].Path })
	return true, prefix, siblings
}

// realPath resolves symbolic links (macOS's /tmp is /private/tmp, and git
// lists the resolved path), falling back to the cleaned absolute path.
func realPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}
