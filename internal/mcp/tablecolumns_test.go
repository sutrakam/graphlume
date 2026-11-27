package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// seedSchemaColumns holds a users table that a schema snapshot declares and
// a migration changes.
func seedSchemaColumns(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	defer w.Close()
	add := func(path string) int64 {
		id, err := w.AddFile(ctx, &model.File{Path: path, Language: "sql", ContentHash: path, ParseStatus: "ok"})
		if err != nil {
			panic(err)
		}
		return id
	}
	schema, mig := add("db/schema.sql"), add("db/migrations/0002_handle.up.sql")
	for _, f := range []int64{schema, mig} {
		if err := w.AddTableAccess(ctx, f, registry.TableAccess{Table: "users", Access: "DDL", Verb: "CREATE", Line: 1, Certain: true}); err != nil {
			panic(err)
		}
	}
	if err := w.AddSchemaColumns(ctx, schema, []registry.SchemaColumn{
		{Table: "users", Column: "email", DataType: "text", Origin: "snapshot", Operation: "declare", Confidence: "high", Line: 1},
	}); err != nil {
		panic(err)
	}
	if err := w.AddSchemaColumns(ctx, mig, []registry.SchemaColumn{
		{Table: "users", Column: "handle", DataType: "text", Origin: "migration", Operation: "add",
			Confidence: "medium", Caveat: "incremental_migrations_not_replayed", Line: 1},
	}); err != nil {
		panic(err)
	}
	if err := w.Flush(ctx); err != nil {
		panic(err)
	}
}

// TestTablesListsColumnsAtTheirSourcesConfidence: tables asked for one table
// lists its columns after it, each at the confidence its source earns, and
// says once what the migration caveat means.
func TestTablesListsColumnsAtTheirSourcesConfidence(t *testing.T) {
	sess := newGraphTestServer(t, seedSchemaColumns)
	res := callTool(t, sess, "tables", map[string]any{"table": "users"})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("tables failed:\n%s", text)
	}
	r := structured(t, res.StructuredContent)
	got := map[string]Item{}
	for _, it := range r.Items {
		got[it.Kind+":"+it.Name] = it
	}
	if _, ok := got["table:users"]; !ok {
		t.Fatalf("the table itself is missing: %+v", r.Items)
	}
	email, handle := got["column:email"], got["column:handle"]
	if email.Confidence != "high" || email.FQN != "table:users.email" || email.Path != "db/schema.sql" ||
		!strings.Contains(email.Why, "declare in snapshot; type text") {
		t.Errorf("email = %+v, want a high snapshot declaration", email)
	}
	if handle.Confidence != "medium" || !strings.Contains(handle.Why, "add in migration") ||
		!strings.Contains(handle.Why, "incremental_migrations_not_replayed") {
		t.Errorf("handle = %+v, want a medium migration add with the caveat", handle)
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "never replayed") {
		t.Errorf("the caveat is not explained: %v", r.Notes)
	}

	// Without a table name, the listing is tables alone.
	res = callTool(t, sess, "tables", map[string]any{})
	for _, it := range structured(t, res.StructuredContent).Items {
		if it.Kind == "column" {
			t.Errorf("a listing of every table carries a column: %+v", it)
		}
	}
}
