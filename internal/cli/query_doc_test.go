package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// A fence is ```sql (a query for graphlume query that must return rows),
// ```sql empty (the same, but the fixture has no matching rows) or
// ```sql graph (a query for the graph tool, no bind parameters).
var sqlFence = regexp.MustCompile("(?s)```sql( empty| graph)?\n(.*?)```")

var toolRows = regexp.MustCompile(`(\d+) row\(s\) returned`)

func queryDoc(t *testing.T) string {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "query-language.md"))
	if err != nil {
		t.Fatalf("read the reference: %v", err)
	}
	return string(doc)
}

// Every sql block in the query-language reference must run, and must return
// rows unless it says otherwise, so a wrong column inside a filter that
// matches nothing cannot pass. Blocks for the graph tool run through the tool.
func TestQueryDocExamplesRun(t *testing.T) {
	parallelTest(t)
	doc := queryDoc(t)
	blocks := sqlFence.FindAllStringSubmatch(doc, -1)
	if len(blocks) < 5 {
		t.Fatalf("want at least 5 sql examples, found %d", len(blocks))
	}
	root := queryFixture(t)
	var cli, graph int
	for i, b := range blocks {
		kind, q := strings.TrimSpace(b[1]), strings.TrimSpace(b[2])
		if kind == "graph" {
			graph++
			out, err := run(t, root, "tool", "call", "graph", "query="+q)
			m := toolRows.FindStringSubmatch(out)
			if err != nil || m == nil {
				t.Errorf("graph example %d failed: %v\n%s\n%s", i+1, err, q, out)
				continue
			}
			if n, _ := strconv.Atoi(m[1]); n == 0 {
				t.Errorf("graph example %d returned no rows:\n%s", i+1, q)
			}
			continue
		}
		cli++
		out, err := run(t, root, "query", q)
		if err != nil {
			t.Errorf("example %d failed: %v\n%s\n%s", i+1, err, q, out)
			continue
		}
		if kind != "empty" && strings.Contains(out, "\n0 row(s).") {
			t.Errorf("example %d returned no rows:\n%s", i+1, q)
		}
	}
	if graph < 2 || cli < 5 {
		t.Errorf("want at least 5 query and 2 graph examples, found %d and %d", cli, graph)
	}
}

// Every table the reference lists must exist, and the three names the graph
// tool's argument text offers that are not tables must be called out.
func TestQueryDocTablesExist(t *testing.T) {
	parallelTest(t)
	doc := queryDoc(t)
	root := queryFixture(t)
	for _, name := range []string{"files", "symbols", "edges", "file_edges", "file_symbols", "symbol_references", "table_accesses", "client_calls"} {
		if !strings.Contains(doc, "| `"+name+"` |") {
			t.Errorf("the reference's Tables list lacks %q", name)
		}
		if out, err := run(t, root, "query", "SELECT 1 FROM "+name+" LIMIT 1"); err != nil {
			t.Errorf("table %q: %v\n%s", name, err, out)
		}
	}
	for _, name := range []string{"references", "http_routes", "data_access"} {
		if out, err := run(t, root, "tool", "call", "graph", "query=SELECT 1 FROM "+name); err == nil {
			t.Errorf("%q is a table now; update the reference:\n%s", name, out)
		}
		if !strings.Contains(doc, "`"+name+"`") {
			t.Errorf("the reference never says %q is not a table", name)
		}
	}
	for _, want := range []string{"graphlume query", ":run", "5000", "15 seconds", "200", "3 seconds"} {
		if !strings.Contains(doc, want) {
			t.Errorf("the reference never mentions %q", want)
		}
	}
}
