package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// previewFixture indexes pkg/svc.go (Add, two parameters) and pkg/use.go (Run,
// which calls Add), and writes the same files under a temporary root so the
// tests can show the disk is untouched.
func previewFixture(t *testing.T) (fullServer, string, string) {
	t.Helper()
	root := t.TempDir()
	svc := "package pkg\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n"
	use := "package pkg\n\nfunc Run() int {\n\treturn Add(1, 2)\n}\n"
	for name, body := range map[string]string{"svc.go": svc, "use.go": use} {
		if err := os.MkdirAll(filepath.Join(root, "pkg"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "pkg", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fs := serverFor(t, func(b *indexBuilder) {
		b.fileText("pkg/svc.go", "go", svc, symDef{name: "Add", kind: model.KindFunction, start: 3, end: 5, params: 2})
		b.fileText("pkg/use.go", "go", use, fn("Run", 3, 5))
		b.call(symKey("pkg/use.go", "Run", 3), symKey("pkg/svc.go", "Add", 3), "Add", "", "pkg/use.go", 4, model.ConfidenceHigh)
	}, withRepoRoot(root))
	return fs, root, svc
}

func TestPreviewEditReportsBrokenCaller(t *testing.T) {
	parallelTest(t)
	fs, _, _ := previewFixture(t)
	res := callTool(t, fs.sess, "preview_edit", map[string]any{
		"path":    "pkg/svc.go",
		"content": "package pkg\n\nfunc Add(a, b, c int) int {\n\treturn a + b + c\n}\n",
	})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("preview_edit failed:\n%s", text)
	}
	if !strings.Contains(text, "Run") || !strings.Contains(text, "parameter count changed from 2 to 3") {
		t.Errorf("the broken caller and the arity change are not reported:\n%s", text)
	}
}

func TestPreviewEditWritesNothing(t *testing.T) {
	parallelTest(t)
	fs, root, svc := previewFixture(t)
	callTool(t, fs.sess, "preview_edit", map[string]any{
		"path":    "pkg/svc.go",
		"content": "package pkg\n\nfunc Add(a, b, c int) int {\n\treturn a + b + c\n}\n",
	})
	got, err := os.ReadFile(filepath.Join(root, "pkg", "svc.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != svc {
		t.Errorf("preview_edit changed the file on disk:\n%s", got)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "pkg"))
	if len(entries) != 2 {
		t.Errorf("preview_edit left %d files in pkg, want 2", len(entries))
	}
}
