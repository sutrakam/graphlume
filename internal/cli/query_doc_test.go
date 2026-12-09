package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var sqlFence = regexp.MustCompile("(?s)```sql\n(.*?)```")

// Every sql block in the query-language reference must run, so the examples
// cannot drift from the tables the index actually has.
func TestQueryDocExamplesRun(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "query-language.md"))
	if err != nil {
		t.Fatalf("read the reference: %v", err)
	}
	blocks := sqlFence.FindAllStringSubmatch(string(doc), -1)
	if len(blocks) < 5 {
		t.Fatalf("want at least 5 sql examples, found %d", len(blocks))
	}
	root := queryFixture(t)
	for i, b := range blocks {
		q := strings.TrimSpace(b[1])
		out, err := run(t, root, "query", q)
		if err != nil {
			t.Errorf("example %d failed: %v\n%s\n%s", i+1, err, q, out)
		}
	}
	for _, name := range []string{"symbols", "edges", "files", "file_edges", "file_symbols", ":run", "graphlume query"} {
		if !strings.Contains(string(doc), name) {
			t.Errorf("the reference never mentions %q", name)
		}
	}
}
