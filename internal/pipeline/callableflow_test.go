package pipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// TestCallableFlowHookReadsTheFile: the resolver hook reads a supported file
// under the root and returns the call through a parameter with the function
// that reaches it; an unsupported language gives nothing.
func TestCallableFlowHookReadsTheFile(t *testing.T) {
	root := t.TempDir()
	src := "def run(cb):\n    cb()\n\ndef target():\n    pass\n\nrun(target)\n"
	if err := os.WriteFile(filepath.Join(root, "app.py"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	hook := callableFlow(root)
	if hook == nil {
		t.Fatal("no hook with a root")
	}
	got := hook(registry.FileRefs{Path: "app.py", Language: "python"})
	if len(got) != 1 || got[0].Line != 2 || got[0].Target != "target" || got[0].TargetLine != 4 {
		t.Fatalf("sites = %+v", got)
	}
	if got := hook(registry.FileRefs{Path: "app.rb", Language: "ruby"}); got != nil {
		t.Fatalf("ruby: want nil, got %+v", got)
	}
	if callableFlow("") != nil {
		t.Fatal("want no hook without a root")
	}
}
