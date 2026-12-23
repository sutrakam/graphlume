package fs

import "testing"

const lfsPointer = "version https://git-lfs.github.com/spec/v1\n" +
	"oid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\n" +
	"size 12345\n"

// A Git LFS pointer is a stand-in for content that is not in the checkout;
// indexing it would add a three-line file that says nothing. It is recorded
// as skipped with reason lfs_pointer. A real file that merely mentions the
// spec text later on is still read.
func TestLFSPointerSkipped(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"assets/model.txt": lfsPointer,
		"docs/note.md":     "# Notes\n\nA pointer starts with: version https://git-lfs.github.com/spec/v1\n",
		"main.go":          "package main\n",
	})
	got := walkTree(t, root, minimalCfg())
	d, ok := lookup(got, "assets/model.txt")
	if !ok || !d.Skipped || d.SkipReason != SkipLFSPointer {
		t.Fatalf("pointer: found=%v skipped=%v reason=%q, want skipped %q", ok, d.Skipped, d.SkipReason, SkipLFSPointer)
	}
	for _, p := range []string{"docs/note.md", "main.go"} {
		if d, ok := lookup(got, p); !ok || d.Skipped {
			t.Errorf("%s: found=%v skipped=%v, want read", p, ok, d.Skipped)
		}
	}
}
