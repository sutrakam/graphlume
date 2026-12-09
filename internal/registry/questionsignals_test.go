package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Ambiguous names are counted per spelling, most first; resolved references
// are not counted.
func TestAmbiguousNamesCountsAndOrders(t *testing.T) {
	ctx := context.Background()
	r, runID, _ := inplaceFixture(t)
	var fileID int64
	if err := r.db.QueryRowContext(ctx, `SELECT id FROM files WHERE path = 'a.go'`).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	add := func(name, res string, line int) {
		t.Helper()
		if _, err := r.db.ExecContext(ctx, `INSERT INTO symbol_references(index_run_id, file_id, name, kind, start_line, resolution)
			VALUES(?,?,?,'reference.call',?,?)`, runID, fileID, name, line, res); err != nil {
			t.Fatal(err)
		}
	}
	add("Run", "ambiguous", 1)
	add("Run", "ambiguous", 2)
	add("Run", "ambiguous", 3)
	add("Get", "ambiguous", 4)
	add("Zed", "ambiguous", 5)
	add("Done", "resolved", 6)

	got, err := r.AmbiguousNames(ctx, runID, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []AmbiguousName{{"Run", 3}, {"Get", 1}, {"Zed", 1}}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if lim, _ := r.AmbiguousNames(ctx, runID, 1); len(lim) != 1 || lim[0].Name != "Run" {
		t.Errorf("limit 1 = %+v", lim)
	}
	if none, _ := r.AmbiguousNames(ctx, runID, 0); len(none) != 0 {
		t.Errorf("limit 0 = %+v", none)
	}
}

// A definition no edge touches is isolated; test files are left out.
func TestIsolatedSymbolsSkipsTestFiles(t *testing.T) {
	ctx := context.Background()
	r, runID, _ := inplaceFixture(t)
	lone := []model.Symbol{inplaceSym(-1, model.KindFunction, "TestLone", 1, 3, 0)}
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "c_test.go", Language: "go", ContentHash: "c1"}, lone, nil); err != nil {
		t.Fatal(err)
	}
	got, err := r.IsolatedSymbols(ctx, runID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "Load" || got[0].Path != "a.go" {
		t.Fatalf("isolated = %+v, want only Load in a.go", got)
	}
}
