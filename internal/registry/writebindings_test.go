package registry

import (
	"context"
	"database/sql"
	"testing"
)

// writeBindings is the one writer behind markBindings, markCallBindings and
// markConfigBindings: a binding to a symbol is written as bound with the
// symbol's id, a binding to nothing as unbound with NULL.
func TestWriteBindings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r, db := newTestRegistry(t)
	if _, err := db.ExecContext(ctx, `CREATE TABLE staged (id INTEGER PRIMARY KEY, bound_symbol_id INTEGER, binding TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO staged (id) VALUES (1), (2), (3)`); err != nil {
		t.Fatal(err)
	}

	if err := r.writeBindings(ctx, "staged", `UPDATE staged SET bound_symbol_id = ?, binding = ? WHERE id = ?`, nil); err != nil {
		t.Fatalf("no bindings: %v", err)
	}
	err := r.writeBindings(ctx, "staged", `UPDATE staged SET bound_symbol_id = ?, binding = ? WHERE id = ?`,
		[]accessBinding{{id: 1, boundTo: 42}, {id: 2}})
	if err != nil {
		t.Fatal(err)
	}

	want := map[int64]struct {
		sym     sql.NullInt64
		binding sql.NullString
	}{
		1: {sql.NullInt64{Int64: 42, Valid: true}, sql.NullString{String: "bound", Valid: true}},
		2: {sql.NullInt64{}, sql.NullString{String: "unbound", Valid: true}},
		3: {sql.NullInt64{}, sql.NullString{}},
	}
	for id, w := range want {
		var sym sql.NullInt64
		var binding sql.NullString
		if err := db.QueryRowContext(ctx, `SELECT bound_symbol_id, binding FROM staged WHERE id = ?`, id).Scan(&sym, &binding); err != nil {
			t.Fatal(err)
		}
		if sym != w.sym || binding != w.binding {
			t.Errorf("row %d = (%v, %v), want (%v, %v)", id, sym, binding, w.sym, w.binding)
		}
	}

	if err := r.writeBindings(ctx, "staged", `UPDATE no_such_table SET binding = ?`, []accessBinding{{id: 1}}); err == nil {
		t.Fatal("a statement that cannot be prepared was not reported")
	}
}
