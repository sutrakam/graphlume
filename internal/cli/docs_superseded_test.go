package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// supersededDocs are pages that were merged into a successor and deleted. A
// page left at the old path would be a second copy that drifts, and every link
// to it is a link to a stale answer, so the paths stay empty.
var supersededDocs = map[string]string{
	"docs/operations/troubleshooting.md":        "docs/troubleshooting.md",
	"docs/operations/performance.md":            "docs/performance.md",
	"docs/concepts/architecture.md":             "docs/architecture.md",
	"docs/concepts/why-not-vector-rag.md":       "docs/WHY_NOT_VECTOR_RAG.md",
	"docs/DESIGN_AND_ARCHITECTURE.md":           "docs/architecture.md",
	"docs/architecture-and-implementation.md":   "docs/architecture.md", // publish: private path
	"docs/GUIDE.md":                             "docs/USER_GUIDE.md",
	"docs/user-manual.md":                       "docs/USER_GUIDE.md",
	"docs/getting-started/quickstart.md":        "docs/USER_GUIDE.md",
	"docs/getting-started/agent-integration.md": "docs/agent-integration.md",
	"docs/reference/accuracy-and-benchmarks.md": "docs/accuracy.md",
}

// TestNoSupersededDocs fails while a superseded page exists again, and while
// the page that replaced it is missing.
func TestNoSupersededDocs(t *testing.T) {
	for old, successor := range supersededDocs {
		if _, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(old))); err == nil {
			t.Errorf("%s exists again; its content lives in %s", old, successor)
		}
		if _, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(successor))); err != nil {
			t.Errorf("successor %s of %s is missing: %v", successor, old, err)
		}
	}
}

// TestVSCodeChangelogLeads110 checks that the extension changelog carries a
// 1.1.0 entry above its 1.0.0 entry (the single v1.1.0 release line).
func TestVSCodeChangelogLeads110(t *testing.T) {
	heading := regexp.MustCompile(`(?m)^## (\d+\.\d+\.\d+)`)
	m := heading.FindAllStringSubmatch(repoFile(t, "editors/vscode/CHANGELOG.md"), -1)
	if len(m) == 0 || m[0][1] != "1.1.0" {
		t.Fatalf("editors/vscode/CHANGELOG.md must lead with a 1.1.0 entry, got %v", m)
	}
}
