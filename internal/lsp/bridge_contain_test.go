package lsp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

// The bridge opens each indexed file in the language server by joining the
// index row's path onto the repository root. A path is index content, and an
// index can be pulled from CI, so a row naming "../x" or a file swapped for a
// symlink that leads out of the repository must not make the bridge read (and
// hand a language server) a file outside the root.
func TestLSPBridgeReadsOnlyFilesInsideTheRepository(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	const mainSrc = "int main() {\n  int x = 0;\n  compute();\n  return x;\n}\n"

	t.Run("control: a file inside the root is opened", func(t *testing.T) {
		installServers(t, map[string]string{"clangd": ""})
		reg, runID, root, _ := cppFixture(false, true).build(t)
		answer(t, root, "src/lib.cpp", 2, 4, 2, 11)
		out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true})
		if s := stepFor(t, out, "cpp"); s.Queried != 1 || s.Resolved != 1 {
			t.Fatalf("step %+v, want the reference queried and resolved", s)
		}
	})

	t.Run("a symlink out of the root", func(t *testing.T) {
		installServers(t, map[string]string{"clangd": ""})
		reg, runID, root, _ := cppFixture(false, true).build(t)
		// Same bytes, so the content hash still matches: only containment
		// can refuse it.
		outside := filepath.Join(t.TempDir(), "main.cpp")
		if err := os.WriteFile(outside, []byte(mainSrc), 0o600); err != nil {
			t.Fatal(err)
		}
		inRepo := filepath.Join(root, "src", "main.cpp")
		if err := os.Remove(inRepo); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, inRepo); err != nil {
			t.Skipf("symlink: %v", err)
		}
		answer(t, root, "src/lib.cpp", 2, 4, 2, 11)
		out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true})
		if s := stepFor(t, out, "cpp"); s.Queried != 0 || s.Resolved != 0 {
			t.Fatalf("step %+v: a file reached through a symlink out of the root was read and opened", s)
		}
	})

	t.Run("a dot-dot path", func(t *testing.T) {
		installServers(t, map[string]string{"clangd": ""})
		fx := cppFixture(false, true)
		fx.files[0].path = "../leak/main.cpp"
		fx.syms[0].file = "../leak/main.cpp"
		fx.ref.file = "../leak/main.cpp"
		reg, runID, root, _ := fx.build(t)
		answer(t, root, "src/lib.cpp", 2, 4, 2, 11)
		out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true})
		if s := stepFor(t, out, "cpp"); s.Queried != 0 || s.Resolved != 0 {
			t.Fatalf("step %+v: an index path with .. was read outside the root", s)
		}
	})
}
