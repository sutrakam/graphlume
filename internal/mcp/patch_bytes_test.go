package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

// Audit 14: patch and preview_edit are dry runs, so they have no apply to go
// stale. What they owe is that the working tree is untouched: every byte of a
// CRLF, BOM, no-final-newline or Latin-1 file is the same after the call.
func TestPatchAndPreviewEditLeaveEveryByte(t *testing.T) {
	parallelTest(t)
	files := map[string]string{
		"crlf.go":   "package p\r\n\r\nfunc F() {}\r\n",
		"bom.go":    "\xEF\xBB\xBFpackage p\n\nfunc G() {}\n",
		"noeol.go":  "package p\n\nfunc H() {}",
		"latin1.go": "package p\n\n// caf\xE9\nfunc K() {}\n",
	}
	root := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fs := serverFor(t, func(b *indexBuilder) {
		for name, body := range files {
			b.fileText(name, "go", body)
		}
	}, withRepoRoot(root), func(d *Deps) { d.Config.AllowEdits = true })
	for name := range files {
		calls := []struct {
			tool string
			args map[string]any
		}{
			{"preview_edit", map[string]any{"path": name, "content": "package p\n\nfunc Z() {}\n"}},
			{"patch", map[string]any{"path": name, "content": "package p\n\nfunc Z() {}\n"}},
			{"patch", map[string]any{"diff": "--- a/" + name + "\n+++ b/" + name + "\n@@ -1 +1 @@\n-package p\n+package q\n"}},
		}
		for _, c := range calls {
			callTool(t, fs.sess, c.tool, c.args)
			if b, _ := os.ReadFile(filepath.Join(root, name)); string(b) != files[name] {
				t.Errorf("%s %v changed %s: %q", c.tool, c.args, name, b)
			}
		}
	}
}
