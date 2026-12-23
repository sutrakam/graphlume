package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Audit 14: a rename's sites are lines the index read. A file whose bytes on
// disk are not the bytes the index read has moved on — its line 3 may now
// hold some other Old — so the preview gives no plan_token for it, and an
// apply can never edit by the index's stale lines.
func TestRenamePreviewOfAFileChangedSinceIndexingGivesNoToken(t *testing.T) {
	parallelTest(t)
	indexed := "package a\n\nfunc Old() {}\n"
	cases := []struct {
		name      string
		onDisk    string
		wantToken bool
	}{
		{"unchanged", indexed, true},
		{"lines shifted", "package a\n\nvar Old = 1 // not the function\n\nfunc Old2() {}\n", false},
		{"same lines, other bytes", "package a\n\nfunc Old() {} // edited\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(tc.onDisk), 0o644); err != nil {
				t.Fatal(err)
			}
			fs := serverFor(t, func(b *indexBuilder) {
				b.fileText("a.go", "go", indexed, fn("Old", 3, 3))
			}, withRepoRoot(root), func(d *Deps) { d.Config.AllowEdits = true })
			res := callTool(t, fs.sess, "rename", map[string]any{"name": "Old", "new_name": "Fresh"})
			text := resultText(res)
			if res.IsError {
				t.Fatalf("rename preview failed:\n%s", text)
			}
			if got := strings.Contains(text, "plan_token="); got != tc.wantToken {
				t.Fatalf("plan_token given: %t, want %t:\n%s", got, tc.wantToken, text)
			}
			if !tc.wantToken && !strings.Contains(text, "changed since it was indexed") {
				t.Errorf("the preview does not say why it cannot be applied:\n%s", text)
			}
			if b, _ := os.ReadFile(filepath.Join(root, "a.go")); string(b) != tc.onDisk {
				t.Errorf("a preview wrote a.go: %q", b)
			}
		})
	}
}
