package git

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/storage/memory"
)

// The pruning differ must be indistinguishable from object.DiffTree except in
// cost. These tests build trees straight into an object store, so they can
// express what a worktree commit cannot: an empty tree, a deprecated file
// mode, a submodule entry, a path that is a file on one side and a directory
// on the other.

// countingStorer counts tree reads. Every tree reached from a root built by
// loadTree is read through it, by either differ.
type countingStorer struct {
	*memory.Storage
	treeReads int
}

func (s *countingStorer) EncodedObject(t plumbing.ObjectType, h plumbing.Hash) (plumbing.EncodedObject, error) {
	if t == plumbing.TreeObject {
		s.treeReads++
	}
	return s.Storage.EncodedObject(t, h)
}

// spec maps a slash-separated path to its content. The mode defaults to a
// regular file; specMode overrides it.
type spec map[string]string

const (
	modeSep      = "\x00mode="
	emptyDirMark = "\x00emptydir"
)

// withMode attaches a file mode to a content string.
func withMode(content string, m filemode.FileMode) string {
	return content + modeSep + m.String()
}

// storeTreeSpec stores the tree described by sp and returns its hash.
func storeTreeSpec(t testing.TB, s storer.EncodedObjectStorer, sp spec) plumbing.Hash {
	t.Helper()
	type node struct {
		files map[string]object.TreeEntry
		dirs  map[string]*node
	}
	newNode := func() *node { return &node{files: map[string]object.TreeEntry{}, dirs: map[string]*node{}} }
	root := newNode()
	for p, content := range sp {
		parts := strings.Split(p, "/")
		n := root
		for _, d := range parts[:len(parts)-1] {
			if n.dirs[d] == nil {
				n.dirs[d] = newNode()
			}
			n = n.dirs[d]
		}
		base := parts[len(parts)-1]
		if content == emptyDirMark {
			if n.dirs[base] == nil {
				n.dirs[base] = newNode()
			}
			continue
		}
		mode := filemode.Regular
		if i := strings.Index(content, modeSep); i >= 0 {
			m, err := filemode.New(content[i+len(modeSep):])
			if err != nil {
				t.Fatalf("mode for %s: %v", p, err)
			}
			mode, content = m, content[:i]
		}
		var h plumbing.Hash
		if mode == filemode.Submodule {
			h = plumbing.ComputeHash(plumbing.CommitObject, []byte(content))
		} else {
			obj := s.NewEncodedObject()
			obj.SetType(plumbing.BlobObject)
			w, err := obj.Writer()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if h, err = s.SetEncodedObject(obj); err != nil {
				t.Fatal(err)
			}
		}
		n.files[base] = object.TreeEntry{Name: base, Mode: mode, Hash: h}
	}
	var write func(n *node) plumbing.Hash
	write = func(n *node) plumbing.Hash {
		tr := &object.Tree{}
		for _, e := range n.files {
			tr.Entries = append(tr.Entries, e)
		}
		for name, d := range n.dirs {
			tr.Entries = append(tr.Entries, object.TreeEntry{Name: name, Mode: filemode.Dir, Hash: write(d)})
		}
		sort.Sort(object.TreeEntrySorter(tr.Entries))
		obj := s.NewEncodedObject()
		if err := tr.Encode(obj); err != nil {
			t.Fatal(err)
		}
		h, err := s.SetEncodedObject(obj)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	return write(root)
}

func loadTree(t testing.TB, s storer.EncodedObjectStorer, h plumbing.Hash) *object.Tree {
	t.Helper()
	tr, err := object.GetTree(s, h)
	if err != nil {
		t.Fatalf("load tree %s: %v", h, err)
	}
	return tr
}

// describe renders a change list with everything a caller can observe: the
// full names, the entries and the hash of the tree holding each side.
func describe(cs object.Changes) []string {
	side := func(e object.ChangeEntry) string {
		if e == (object.ChangeEntry{}) {
			return "-"
		}
		th := "<nil>"
		if e.Tree != nil {
			th = e.Tree.Hash.String()[:8]
		}
		return fmt.Sprintf("%s[%s %s %s in %s]", e.Name, e.TreeEntry.Name, e.TreeEntry.Mode, e.TreeEntry.Hash.String()[:8], th)
	}
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = side(c.From) + " -> " + side(c.To)
	}
	return out
}

func assertSameChanges(t *testing.T, label string, want, got object.Changes) {
	t.Helper()
	w, g := describe(want), describe(got)
	if strings.Join(w, "\n") != strings.Join(g, "\n") {
		t.Fatalf("%s: change lists differ\nwant (%d):\n  %s\ngot (%d):\n  %s",
			label, len(w), strings.Join(w, "\n  "), len(g), strings.Join(g, "\n  "))
	}
}

func treeDiffCases() []struct {
	name     string
	from, to spec
} {
	long := strings.Repeat("line of text that stays put\n", 40)
	return []struct {
		name     string
		from, to spec
	}{
		{"root file added", spec{"a.go": "a"}, spec{"a.go": "a", "b.go": "b"}},
		{"root file deleted", spec{"a.go": "a", "b.go": "b"}, spec{"a.go": "a"}},
		{"root file modified", spec{"a.go": "a", "b.go": "b"}, spec{"a.go": "a2", "b.go": "b"}},
		{"nested modify among unchanged dirs", spec{
			"x/1.go": "1", "x/y/2.go": "2", "x/y/z/3.go": "3", "w/4.go": "4", "v/5.go": "5",
		}, spec{
			"x/1.go": "1", "x/y/2.go": "2", "x/y/z/3.go": "3 changed", "w/4.go": "4", "v/5.go": "5",
		}},
		{"directory added", spec{"a.go": "a"}, spec{"a.go": "a", "d/e/f.go": "f", "d/g.go": "g"}},
		{"directory deleted", spec{"a.go": "a", "d/e/f.go": "f", "d/g.go": "g"}, spec{"a.go": "a"}},
		{"file becomes directory", spec{"p": "file", "q.go": "q"}, spec{"p/inner.go": "i", "p/deep/x.go": "x", "q.go": "q"}},
		{"directory becomes file", spec{"p/inner.go": "i", "p/deep/x.go": "x", "q.go": "q"}, spec{"p": "file", "q.go": "q"}},
		{"mode change only", spec{"run.sh": "echo"}, spec{"run.sh": withMode("echo", filemode.Executable)}},
		{"symlink to regular", spec{"l": withMode("target", filemode.Symlink)}, spec{"l": "target"}},
		{"deprecated mode equals regular", spec{"old": withMode("x", filemode.Deprecated)}, spec{"old": "x"}},
		{"deprecated mode with new content", spec{"old": withMode("x", filemode.Deprecated)}, spec{"old": "y"}},
		{"submodule moved", spec{"sub": withMode("c1", filemode.Submodule)}, spec{"sub": withMode("c2", filemode.Submodule)}},
		{"submodule replaces directory", spec{"sub/a.go": "a"}, spec{"sub": withMode("c1", filemode.Submodule)}},
		{"name ordering differs from git order", spec{
			"a.go": "1", "a/b.go": "2", "a-b/c.go": "3", "a0": "4",
		}, spec{
			"a.go": "1x", "a/b.go": "2x", "a-b/c.go": "3x", "a0": "4x",
		}},
		{"empty tree on from side", spec{"e": emptyDirMark, "k.go": "k"}, spec{"e/now.go": "n", "k.go": "k"}},
		{"empty tree on to side", spec{"e/now.go": "n", "k.go": "k"}, spec{"e": emptyDirMark, "k.go": "k"}},
		{"empty directory added", spec{"k.go": "k"}, spec{"k.go": "k", "e": emptyDirMark}},
		{"rename nested", spec{"src/pkg/big.go": long, "src/keep.go": "keep"}, spec{"src/moved/big.go": long, "src/keep.go": "keep"}},
		{"rename with edit", spec{"old/name.go": long + "tail\n"}, spec{"new/name.go": long + "tail changed\n"}},
		{"everything at once", spec{
			"README": "r", "cmd/main.go": "m", "internal/a/a.go": "a", "internal/b/b.go": long,
			"internal/c/c.go": "c", "docs/x.md": "x", "tool": "t", "script": "s",
		}, spec{
			"README": "r2", "cmd/main.go": "m", "internal/a/a.go": "a", "internal/bb/b.go": long,
			"internal/c/c.go": withMode("c", filemode.Executable), "tool/now/dir.go": "d",
			"script": withMode("s", filemode.Symlink), "new.go": "n",
		}},
	}
}

func TestDiffTreesMatchesGoGit(t *testing.T) {
	ctx := context.Background()
	for _, tc := range treeDiffCases() {
		t.Run(tc.name, func(t *testing.T) {
			s := memory.NewStorage()
			from := loadTree(t, s, storeTreeSpec(t, s, tc.from))
			to := loadTree(t, s, storeTreeSpec(t, s, tc.to))

			for _, pair := range []struct {
				label string
				a, b  *object.Tree
			}{
				{"forward", from, to},
				{"reverse", to, from},
				{"from nothing", nil, to},
				{"to nothing", from, nil},
				{"same tree", to, to},
			} {
				want, err := object.DiffTreeContext(ctx, pair.a, pair.b)
				if err != nil {
					t.Fatalf("%s: object.DiffTree: %v", pair.label, err)
				}
				got, err := diffTrees(ctx, pair.a, pair.b)
				if err != nil {
					t.Fatalf("%s: diffTrees: %v", pair.label, err)
				}
				assertSameChanges(t, pair.label, want, got)

				opts := &object.DiffTreeOptions{DetectRenames: true, RenameScore: 60}
				wantR, err := object.DiffTreeWithOptions(ctx, pair.a, pair.b, opts)
				if err != nil {
					t.Fatalf("%s: object.DiffTreeWithOptions: %v", pair.label, err)
				}
				gotR, err := diffTreesWithOptions(ctx, pair.a, pair.b, opts)
				if err != nil {
					t.Fatalf("%s: diffTreesWithOptions: %v", pair.label, err)
				}
				assertSameChanges(t, pair.label+" with renames", wantR, gotR)
			}
		})
	}
}

// TestDiffTreesDeprecatedModeIsRegular covers a mode that encoding a tree
// rewrites, so it can only arrive in a tree read from an old repository: the
// trees are built in memory, with root-level entries only so nothing is read.
func TestDiffTreesDeprecatedModeIsRegular(t *testing.T) {
	blob := plumbing.ComputeHash(plumbing.BlobObject, []byte("x"))
	other := plumbing.ComputeHash(plumbing.BlobObject, []byte("y"))
	tree := func(id string, es ...object.TreeEntry) *object.Tree {
		return &object.Tree{Hash: plumbing.ComputeHash(plumbing.TreeObject, []byte(id)), Entries: es}
	}
	from := tree("from",
		object.TreeEntry{Name: "same", Mode: filemode.Deprecated, Hash: blob},
		object.TreeEntry{Name: "edited", Mode: filemode.Deprecated, Hash: blob},
		object.TreeEntry{Name: "exec", Mode: filemode.Deprecated, Hash: blob},
	)
	to := tree("to",
		object.TreeEntry{Name: "same", Mode: filemode.Regular, Hash: blob},
		object.TreeEntry{Name: "edited", Mode: filemode.Regular, Hash: other},
		object.TreeEntry{Name: "exec", Mode: filemode.Executable, Hash: blob},
	)
	ctx := context.Background()
	want, err := object.DiffTreeContext(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	got, err := diffTrees(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	assertSameChanges(t, "deprecated mode", want, got)
	if len(got) != 2 {
		t.Fatalf("changes = %v, want edited and exec only", describe(got))
	}
}

func TestDiffTreesHonoursCancellation(t *testing.T) {
	s := memory.NewStorage()
	from := loadTree(t, s, storeTreeSpec(t, s, spec{"a/b.go": "1"}))
	to := loadTree(t, s, storeTreeSpec(t, s, spec{"a/b.go": "2"}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := diffTrees(ctx, from, to)
	if !errors.Is(err, object.ErrCanceled) {
		t.Fatalf("diffTrees on a canceled context: err = %v, want object.ErrCanceled", err)
	}
	if got := wrapCanceled(ctx, err); !errors.Is(got, context.Canceled) {
		t.Fatalf("wrapCanceled: %v, want context.Canceled", got)
	}
}

// TestDiffTreesSkipsEqualSubtrees is the point of the differ: a one-file change
// in a wide repository reads the trees on the changed path and nothing else.
func TestDiffTreesSkipsEqualSubtrees(t *testing.T) {
	const dirs, perDir = 60, 5
	from, to := spec{}, spec{}
	for d := 0; d < dirs; d++ {
		for f := 0; f < perDir; f++ {
			p := path.Join(fmt.Sprintf("pkg%02d", d), fmt.Sprintf("sub%d", f%2), fmt.Sprintf("f%d.go", f))
			from[p], to[p] = p, p
		}
	}
	changed := "pkg07/sub1/f3.go"
	to[changed] = "edited"

	s := &countingStorer{Storage: memory.NewStorage()}
	fromHash, toHash := storeTreeSpec(t, s, from), storeTreeSpec(t, s, to)
	ctx := context.Background()

	count := func(diff func(a, b *object.Tree) (object.Changes, error)) (object.Changes, int) {
		t.Helper()
		a, b := loadTree(t, s, fromHash), loadTree(t, s, toHash)
		s.treeReads = 0
		cs, err := diff(a, b)
		if err != nil {
			t.Fatal(err)
		}
		return cs, s.treeReads
	}
	want, oldReads := count(func(a, b *object.Tree) (object.Changes, error) { return object.DiffTreeContext(ctx, a, b) })
	got, newReads := count(func(a, b *object.Tree) (object.Changes, error) { return diffTrees(ctx, a, b) })
	assertSameChanges(t, "wide repository", want, got)
	if len(got) != 1 || got[0].To.Name != changed {
		t.Fatalf("changes = %v, want only %s", describe(got), changed)
	}

	// The changed path crosses pkg07 and pkg07/sub1 on each side: four reads.
	if newReads > 4 {
		t.Errorf("diffTrees read %d trees, want at most 4 (object.DiffTree read %d)", newReads, oldReads)
	}
	if oldReads < dirs {
		t.Logf("object.DiffTree read only %d trees; the comparison no longer shows the gap", oldReads)
	}
	t.Logf("tree reads: object.DiffTree %d, diffTrees %d", oldReads, newReads)
}
