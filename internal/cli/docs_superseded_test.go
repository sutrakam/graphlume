package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// supersededDocs maps each superseded page to the page that replaced it. The
// old path stays as a one-line pointer so existing links still land somewhere
// useful; the content lives only in the successor.
var supersededDocs = map[string]string{
	"docs/operations/troubleshooting.md": "docs/troubleshooting.md",
	"docs/concepts/architecture.md":      "docs/DESIGN_AND_ARCHITECTURE.md",
	"docs/operations/performance.md":     "docs/performance.md",
}

// TestNoSupersededDocs fails while a superseded page carries its own content
// again: a pointer is under 5 lines and links to the successor, which exists.
func TestNoSupersededDocs(t *testing.T) {
	for old, successor := range supersededDocs {
		body := repoFile(t, old)
		lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
		if len(lines) >= 5 {
			t.Errorf("%s has %d lines; a superseded page must be a pointer under 5 lines", old, len(lines))
		}
		rel, err := filepath.Rel(filepath.Dir(filepath.FromSlash(old)), filepath.FromSlash(successor))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body, "("+filepath.ToSlash(rel)+")") {
			t.Errorf("%s does not link to its successor as (%s)", old, filepath.ToSlash(rel))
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
