package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sutrakam/graphlume/internal/config"
)

func TestSearchGraphTool(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPFull))
	ctx := context.Background()

	// 1. Successful SELECT query
	res, err := fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graph",
		Arguments: map[string]any{
			"query": "SELECT count(*) AS total_symbols FROM symbols",
		},
	})
	if err != nil {
		t.Fatalf("call graph: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty content from graph")
	}
	text := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(text, "total_symbols") {
		t.Errorf("expected table with total_symbols, got: %s", text)
	}

	// 2. Reject mutating query
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graph",
		Arguments: map[string]any{
			"query": "DROP TABLE symbols",
		},
	})
	if err != nil {
		t.Fatalf("call graph drop: %v", err)
	}
	errText := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(errText, "Query rejected or failed") {
		t.Errorf("expected rejection, got: %s", errText)
	}
}

// A graph row is the index's record of repository content: a symbol's doc and
// signature columns hold text the repository wrote. The table therefore
// renders under SOURCE EVIDENCE, below GraphLume's own one-line statement,
// never as unlabelled text.
func TestGraphRowsAreSourceEvidence(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPFull))
	text, _ := answer(t, fs.sess, "graph", map[string]any{"query": "SELECT name FROM symbols ORDER BY name"})
	meta, evidence, ok := strings.Cut(text, "=== SOURCE EVIDENCE ===")
	if !ok {
		t.Fatalf("graph rows are not framed as SOURCE EVIDENCE:\n%s", text)
	}
	if !strings.HasPrefix(meta, "=== SYSTEM METADATA ===\n") {
		t.Errorf("graph answer does not open with SYSTEM METADATA:\n%s", text)
	}
	if strings.Contains(meta, "| name |") {
		t.Errorf("graph rows rendered above SOURCE EVIDENCE:\n%s", meta)
	}
	if !strings.Contains(evidence, "| name |") || !strings.Contains(evidence, "Query returned") {
		t.Errorf("graph table missing from SOURCE EVIDENCE:\n%s", evidence)
	}
}

func TestGraphToolStructuredRows(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPFull))
	_, res := answer(t, fs.sess, "graph", map[string]any{
		"query": "SELECT name, 'A | B' AS sig FROM symbols WHERE name = 'entry'",
	})
	if res.IsError {
		t.Fatalf("graph error: %v", res)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var got Response
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Columns) != 2 || got.Columns[0] != "name" || got.Columns[1] != "sig" {
		t.Fatalf("Columns = %v, want [name sig]", got.Columns)
	}
	if len(got.Rows) != 1 || len(got.Rows[0]) != 2 || got.Rows[0][1] != "A | B" {
		t.Fatalf("Rows = %v, want [[entry \"A | B\"]]", got.Rows)
	}
}

// TestGraphErrorHasHint: a rejected query is an invalid_argument whose hint
// names the tables and columns the query may use.
func TestGraphErrorHasHint(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPFull))
	text, res := answer(t, fs.sess, "graph", map[string]any{"query": "SELECT nope FROM no_such_table"})
	if !res.IsError {
		t.Fatalf("a bad query must be an error:\n%s", text)
	}
	for _, want := range []string{"error_code: invalid_argument", "symbols(", "edges_v(", "evidence_file", "symbol_references(", "table_accesses(", "client_calls("} {
		if !strings.Contains(text, want) {
			t.Errorf("graph error lacks %q:\n%s", want, text)
		}
	}
	for _, bad := range []string{"http_routes", "data_access"} {
		if strings.Contains(text, bad) {
			t.Errorf("graph error names nonexistent table %q:\n%s", bad, text)
		}
	}
}
