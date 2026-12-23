package git

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// diffTrees reports the same changes as object.DiffTreeContext, in the same
// order, without reading the trees it does not need.
//
// # Why go-git's differ is not used directly
//
// object.DiffTree wraps each tree in a merkletrie noder, and listing a
// directory's children through that noder runs a TreeWalker that loads the
// tree object of EVERY subdirectory it lists, recursion off or not. The
// merkletrie walk then asks both sides of each same-named pair for their child
// count before it looks at their hashes. So a diff of two commits that differ
// in one file still reads every tree directly below every directory on the
// changed path, and the root's children alone are most of a repository's top
// level. Measured on this repository, HEAD~20..HEAD spent seconds reading trees
// whose hashes were equal and whose contents could not matter.
//
// The walk here compares entries by hash and mode first and opens a
// subdirectory only when both sides hold a directory of that name with
// different hashes, or when one side's directory has to be listed file by file
// because it was added or removed.
//
// # What "the same changes" means
//
// Everything a caller of object.DiffTree can observe is reproduced:
//
//   - children are visited in plain byte order of their names (merkletrie's
//     order, not git's tree order, which sorts a directory as "name/");
//   - an entry's identity is its hash plus its mode, with the deprecated
//     group-writable file mode counted as a regular file, as treenoder does;
//   - a directory is an entry whose mode is exactly filemode.Dir, so a
//     submodule is a file-like entry;
//   - a name that is a file on one side and a directory on the other is a
//     delete of the old side, then an insert of the new, each recursive;
//   - an added or removed directory contributes one change per file below it
//     and nothing for itself, so an empty directory contributes nothing;
//   - each ChangeEntry carries the full slash-joined path, the entry, and the
//     tree that holds it.
//
// A canceled context returns object.ErrCanceled, as go-git's differ does, so
// wrapCanceled turns it into the context's own error at the call sites.
func diffTrees(ctx context.Context, from, to *object.Tree) (object.Changes, error) {
	d := treeDiffer{ctx: ctx, out: object.Changes{}}
	if err := d.diffDir("", from, to); err != nil {
		return nil, err
	}
	return d.out, nil
}

// diffTreesWithOptions is diffTrees followed by go-git's own rename detection,
// which is what object.DiffTreeWithOptions does after its walk. A nil opts
// means no rename detection, as it does there.
func diffTreesWithOptions(ctx context.Context, from, to *object.Tree, opts *object.DiffTreeOptions) (object.Changes, error) {
	changes, err := diffTrees(ctx, from, to)
	if err != nil {
		return nil, err
	}
	if opts == nil || !opts.DetectRenames {
		return changes, nil
	}
	return object.DetectRenames(changes, opts)
}

type treeDiffer struct {
	ctx context.Context
	out object.Changes
}

func (d *treeDiffer) canceled() error {
	if d.ctx.Err() != nil {
		return object.ErrCanceled
	}
	return nil
}

// diffDir diffs the children of two directories found at prefix. Either may be
// nil, standing for a side where the directory does not exist.
func (d *treeDiffer) diffDir(prefix string, from, to *object.Tree) error {
	if err := d.canceled(); err != nil {
		return err
	}
	if from != nil && to != nil && from.Hash == to.Hash {
		return nil
	}

	fe, te := sortedEntries(from), sortedEntries(to)
	i, j := 0, 0
	for i < len(fe) || j < len(te) {
		var cmp int
		switch {
		case i == len(fe):
			cmp = 1
		case j == len(te):
			cmp = -1
		default:
			cmp = strings.Compare(fe[i].Name, te[j].Name)
		}

		var err error
		switch {
		case cmp < 0:
			err = d.addAll(prefix, from, fe[i], false)
			i++
		case cmp > 0:
			err = d.addAll(prefix, to, te[j], true)
			j++
		default:
			err = d.diffEntry(prefix, from, fe[i], to, te[j])
			i++
			j++
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// diffEntry compares two entries of the same name.
func (d *treeDiffer) diffEntry(prefix string, fromTree *object.Tree, f object.TreeEntry, toTree *object.Tree, t object.TreeEntry) error {
	if f.Hash == t.Hash && identityMode(f.Mode) == identityMode(t.Mode) {
		return nil
	}

	fromDir, toDir := f.Mode == filemode.Dir, t.Mode == filemode.Dir
	switch {
	case !fromDir && !toDir:
		d.out = append(d.out, &object.Change{
			From: changeEntry(prefix, fromTree, f),
			To:   changeEntry(prefix, toTree, t),
		})
		return nil
	case fromDir != toDir:
		if err := d.addAll(prefix, fromTree, f, false); err != nil {
			return err
		}
		return d.addAll(prefix, toTree, t, true)
	}

	fromSub, err := subtree(fromTree, f)
	if err != nil {
		return err
	}
	toSub, err := subtree(toTree, t)
	if err != nil {
		return err
	}
	return d.diffDir(joinPath(prefix, f.Name), fromSub, toSub)
}

// addAll records e as inserted (or deleted): itself if it is file-like, every
// file below it if it is a directory.
func (d *treeDiffer) addAll(prefix string, parent *object.Tree, e object.TreeEntry, insert bool) error {
	if e.Mode != filemode.Dir {
		ce := changeEntry(prefix, parent, e)
		if insert {
			d.out = append(d.out, &object.Change{To: ce})
		} else {
			d.out = append(d.out, &object.Change{From: ce})
		}
		return nil
	}
	if err := d.canceled(); err != nil {
		return err
	}
	sub, err := subtree(parent, e)
	if err != nil {
		return err
	}
	dir := joinPath(prefix, e.Name)
	for _, child := range sortedEntries(sub) {
		if err := d.addAll(dir, sub, child, insert); err != nil {
			return err
		}
	}
	return nil
}

func subtree(parent *object.Tree, e object.TreeEntry) (*object.Tree, error) {
	sub, err := parent.Tree(e.Name)
	if err != nil {
		return nil, fmt.Errorf("read tree %s (%s): %w", e.Name, e.Hash, err)
	}
	return sub, nil
}

func changeEntry(prefix string, parent *object.Tree, e object.TreeEntry) object.ChangeEntry {
	return object.ChangeEntry{Name: joinPath(prefix, e.Name), Tree: parent, TreeEntry: e}
}

// sortedEntries returns t's entries in byte order of their names. The tree's
// own slice is in git order and is left alone.
func sortedEntries(t *object.Tree) []object.TreeEntry {
	if t == nil || len(t.Entries) == 0 {
		return nil
	}
	es := make([]object.TreeEntry, len(t.Entries))
	copy(es, t.Entries)
	sort.Slice(es, func(i, j int) bool { return es[i].Name < es[j].Name })
	return es
}

// identityMode is the mode as it takes part in an entry's identity.
func identityMode(m filemode.FileMode) filemode.FileMode {
	if m == filemode.Deprecated {
		return filemode.Regular
	}
	return m
}

func joinPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "/" + name
}
