package pipeline

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func (h *harness) tableColumns(table string) []string {
	h.t.Helper()
	cols, err := h.reg.TableColumns(context.Background(), h.runID, table)
	if err != nil {
		h.t.Fatal(err)
	}
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, fmt.Sprintf("%s %s %s %s %s:%d %s", c.Column, c.Operation, c.Confidence,
			c.Origin, c.Path, c.Line, c.Caveat))
	}
	return out
}

// TestSchemaColumnsAreIndexedAndFollowEdits: a full index records what the
// snapshot and each migration say about a table's columns, and an
// incremental update replaces a file's facts when it changes and drops them
// when it goes.
func TestSchemaColumnsAreIndexedAndFollowEdits(t *testing.T) {
	h := newHarness(t, map[string]string{
		"db/schema.sql":                    "CREATE TABLE users (\n  id bigint PRIMARY KEY,\n  email text NOT NULL\n);\n",
		"db/migrations/0002_handle.up.sql": "ALTER TABLE users ADD COLUMN handle text;\n",
		"internal/users/users.go":          "package users\n\nfunc Get() {}\n",
	})
	got := strings.Join(h.tableColumns("users"), "\n")
	want := strings.Join([]string{
		"email declare high snapshot db/schema.sql:1 ",
		"handle add medium migration db/migrations/0002_handle.up.sql:1 incremental_migrations_not_replayed",
		"id declare high snapshot db/schema.sql:1 ",
	}, "\n")
	if got != want {
		t.Fatalf("after the full index:\n got %s\nwant %s", got, want)
	}

	h.write("db/migrations/0002_handle.up.sql", "ALTER TABLE users DROP COLUMN email;\n")
	h.sync()
	got = strings.Join(h.tableColumns("users"), "\n")
	want = strings.Join([]string{
		"email drop low migration db/migrations/0002_handle.up.sql:1 incremental_migrations_not_replayed",
		"email declare high snapshot db/schema.sql:1 ",
		"id declare high snapshot db/schema.sql:1 ",
	}, "\n")
	if got != want {
		t.Fatalf("after editing the migration:\n got %s\nwant %s", got, want)
	}

	h.remove("db/migrations/0002_handle.up.sql")
	h.sync()
	if got := h.tableColumns("users"); len(got) != 2 {
		t.Fatalf("after deleting the migration: %v", got)
	}
}
