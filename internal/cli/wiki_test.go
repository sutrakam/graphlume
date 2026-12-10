package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWikiPagesFromGraph(t *testing.T) {
	parallelTest(t)
	root := communitiesFixture(t)
	out, err := run(t, root, "wiki", "--out", "docs/wiki")
	if err != nil {
		t.Fatalf("wiki: %v\n%s", err, out)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, "docs", "wiki", name))
		if err != nil {
			t.Fatalf("page %s: %v", name, err)
		}
		return string(b)
	}
	index := read("index.md")
	for _, want := range []string{"billing.md", "shipping.md"} {
		if !strings.Contains(index, want) {
			t.Errorf("index.md does not link %s:\n%s", want, index)
		}
	}
	billing := read("billing.md")
	for _, want := range []string{"# billing", "## Entry points", "## Key symbols", "CreateInvoice", "## Routes", "## Tables", "billing/invoice.go"} {
		if !strings.Contains(billing, want) {
			t.Errorf("billing.md is missing %q:\n%s", want, billing)
		}
	}
	if strings.Contains(billing, "PrintLabel") {
		t.Errorf("billing.md names a symbol of another community:\n%s", billing)
	}
	// Two runs write the same bytes.
	if _, err := run(t, root, "wiki", "--out", "docs/wiki"); err != nil {
		t.Fatal(err)
	}
	if again := read("billing.md"); again != billing {
		t.Errorf("a second run changed billing.md")
	}
}

func TestWikiNoNetwork(t *testing.T) {
	root := communitiesFixture(t)
	t.Setenv("GRAPHLUME_OFFLINE", "1")
	if out, err := run(t, root, "wiki", "--out", "wiki"); err != nil {
		t.Fatalf("wiki offline: %v\n%s", err, out)
	}
	// Without --llm there is no model client: the command's source names no
	// network package and the flag does not exist.
	src, err := os.ReadFile("wiki.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"net/http", "internal/download", `"net"`} {
		if strings.Contains(string(src), banned) {
			t.Errorf("wiki.go imports %s", banned)
		}
	}
	if _, err := run(t, root, "wiki", "--out", "wiki", "--llm"); err == nil {
		t.Error("--llm is accepted, but no model is wired in")
	}
}
