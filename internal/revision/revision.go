// Package revision opens an index of the repository as it was at another
// commit, so a question can be answered there instead of at the working tree.
//
// The index comes from one of two places. When the shared store keeps a
// committed index of that commit, it is used as it is, read-only. Otherwise
// the commit is checked out into a temporary, detached worktree (through
// internal/gitexec), a caller-supplied builder indexes that tree, the index is
// moved out and the worktree is removed at once; the index itself is removed
// by Close. Either way the answer is labelled with the commit it describes and
// with the files that index could not parse.
package revision

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"
	"github.com/satyendrakumarsingh/graphlume/internal/janitor"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// ErrNotKept is what a Finder returns when the store keeps no index of the
// commit: the revision is then built into a temporary index.
var ErrNotKept = sharedstore.ErrNoSnapshot

// Source says where a revision's index came from.
type Source string

const (
	// SourceSnapshot is a committed index the shared store keeps.
	SourceSnapshot Source = "snapshot"
	// SourceTemporary is an index built for this question from a temporary
	// checkout of the commit, removed when the answer is done.
	SourceTemporary Source = "temporary"
)

// Finder returns the path of the kept index of commit (a full id) in the
// shared store of the repository at root, or an error wrapping ErrNotKept.
type Finder func(root, commit string) (string, error)

// Builder indexes the checkout at tree and returns the path of the index it
// wrote. It must not register the tree anywhere that outlives the call: the
// tree is removed as soon as it returns.
type Builder func(ctx context.Context, tree string) (string, error)

// Options are Open's collaborators. A nil Find uses the shared store; a nil
// Build answers only from kept indexes. TempDir is where temporary indexes
// are built ("" is the system's temporary directory).
type Options struct {
	Find    Finder
	Build   Builder
	TempDir string
}

// Index is an index of the repository at one commit.
type Index struct {
	// Rev is the revision as asked; Commit the full id it names.
	Rev    string
	Commit string
	// Path is the index file; open it read-only.
	Path   string
	Source Source
	// Parse is what happened to every file of the index's committed run.
	Parse registry.ParseSummary

	dir string // the temporary directory Close removes; "" for a snapshot
}

// maxNamedFailures bounds the files a note names.
const maxNamedFailures = 5

// Open returns an index of the repository at root as it was at rev. The
// caller must Close it.
func Open(ctx context.Context, root, rev string, opt Options) (*Index, error) {
	commit, err := resolve(ctx, root, rev)
	if err != nil {
		return nil, err
	}
	find := opt.Find
	if find == nil {
		find = sharedstore.FindCommitted
	}
	ix := &Index{Rev: rev, Commit: commit}
	p, findErr := find(root, commit)
	if findErr == nil {
		ix.Path, ix.Source = p, SourceSnapshot
	} else {
		if opt.Build == nil {
			return nil, fmt.Errorf("no index of %s is kept and none can be built here: %w", short(commit), findErr)
		}
		if err := ix.build(ctx, root, opt); err != nil {
			return nil, err
		}
	}
	if err := ix.readParse(ctx); err != nil {
		_ = ix.Close()
		return nil, err
	}
	return ix, nil
}

// resolve names the commit rev means in the repository at root.
func resolve(ctx context.Context, root, rev string) (string, error) {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return "", errors.New("no revision given: pass a commit, branch or tag")
	}
	if strings.HasPrefix(rev, "-") {
		return "", fmt.Errorf("%q is not a revision: it starts with '-'", rev)
	}
	out, err := gitexec.Command(ctx, root, "rev-parse", "--verify", "--quiet", rev+"^{commit}").Output()
	commit := strings.TrimSpace(string(out))
	if err != nil || commit == "" {
		return "", fmt.Errorf("git cannot name a commit %q in %s", rev, root)
	}
	return commit, nil
}

// build checks commit out into a temporary worktree, indexes it with
// opt.Build, moves the index out and removes the worktree, whatever happened.
func (ix *Index) build(ctx context.Context, root string, opt Options) (err error) {
	// Claimed for this process, so a janitor sweep (init, index, watch)
	// removes it, and the worktree registration it left, only once this
	// process is gone: a killed build does not leak a full index.
	dir, _, err := janitor.MkdirTemp(opt.TempDir, "graphlume-at-"+short(ix.Commit)+"-")
	if err != nil {
		return fmt.Errorf("make a temporary directory for %s: %w", short(ix.Commit), err)
	}
	ix.dir = dir
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
			ix.dir = ""
		}
	}()
	tree := filepath.Join(dir, "tree")
	if out, err := gitexec.Command(ctx, root, "worktree", "add", "--detach", "--quiet", tree, ix.Commit).CombinedOutput(); err != nil {
		removeWorktree(root, tree)
		return fmt.Errorf("check out %s into a temporary tree: %w: %s", short(ix.Commit), err, strings.TrimSpace(string(out)))
	}
	defer removeWorktree(root, tree)

	built, err := opt.Build(ctx, tree)
	if err != nil {
		return fmt.Errorf("index %s: %w", short(ix.Commit), err)
	}
	ix.Path, ix.Source = filepath.Join(dir, "index.db"), SourceTemporary
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Rename(built+suffix, ix.Path+suffix); err != nil && (suffix == "" || !errors.Is(err, os.ErrNotExist)) {
			return fmt.Errorf("keep the index of %s: %w", short(ix.Commit), err)
		}
	}
	return nil
}

// removeWorktree unregisters and deletes a temporary worktree. It runs on a
// fresh context: a cancelled question must still clean up after itself.
func removeWorktree(root, tree string) {
	ctx := context.Background()
	if gitexec.Command(ctx, root, "worktree", "remove", "--force", tree).Run() != nil {
		_ = os.RemoveAll(tree)
		_ = gitexec.Command(ctx, root, "worktree", "prune").Run()
	}
}

// readParse reads the parse summary of the index's committed run.
func (ix *Index) readParse(ctx context.Context) error {
	db, err := store.Open(ctx, store.Options{Path: ix.Path, ReadOnly: true})
	if err != nil {
		return fmt.Errorf("open the index of %s: %w", short(ix.Commit), err)
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		return fmt.Errorf("the index of %s has no committed run: %w", short(ix.Commit), err)
	}
	if run == nil {
		return fmt.Errorf("the index of %s has no committed run", short(ix.Commit))
	}
	ix.Parse, err = reg.ParseSummary(ctx, run.ID)
	return err
}

// Short is the commit abbreviated to twelve digits.
func (ix *Index) Short() string { return short(ix.Commit) }

// Label says which commit an answer describes and where its index came from.
func (ix *Index) Label() string {
	from := "the index the shared store keeps for it"
	if ix.Source == SourceTemporary {
		from = "a temporary index built from that commit"
	}
	return fmt.Sprintf("At commit %s (%s), from %s.", ix.Short(), ix.Rev, from)
}

// Notes are the caveats of an answer at this revision: the files its index
// could not parse, by name.
func (ix *Index) Notes() []string {
	n := ix.Parse.Abandoned()
	if n == 0 {
		return nil
	}
	var names []string
	for _, f := range append(append([]registry.FileNote{}, ix.Parse.FailedFiles...), ix.Parse.IncompleteFiles...) {
		if len(names) == maxNamedFailures {
			break
		}
		names = append(names, f.Path)
	}
	more := ""
	if int64(len(names)) < n {
		more = fmt.Sprintf(" and %d more", n-int64(len(names)))
	}
	return []string{fmt.Sprintf("At %s, %d file(s) could not be parsed, so what they define or call is missing from this answer: %s%s.",
		ix.Short(), n, strings.Join(names, ", "), more)}
}

// Close removes a temporary index. A kept snapshot is left as it is.
func (ix *Index) Close() error {
	if ix == nil || ix.dir == "" {
		return nil
	}
	dir := ix.dir
	ix.dir = ""
	return os.RemoveAll(dir)
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}
