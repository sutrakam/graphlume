package registry

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestDefinitionsMatchingRunsTheTextQueryOnce: the ids are not handed to the
// text index, which would run the query once for each, and the answer is the
// one it gives with them.
func TestDefinitionsMatchingRunsTheTextQueryOnce(t *testing.T) {
	ctx := context.Background()
	reg, db := newTestRegistry(t)
	words := []string{"alpha", "beta", "alpha beta", "gamma"}
	var ids []int64
	for i := range int64(40) {
		if _, err := db.ExecContext(ctx, `INSERT INTO defs_fts(rowid, expanded) VALUES(?, ?)`, 3*i+1, words[i%4]); err != nil {
			t.Fatal(err)
		}
		// Every other definition is asked about, in descending order, and an
		// id no row has beside it.
		if i%2 == 0 {
			ids = append([]int64{3*i + 1, 3*i + 2}, ids...)
		}
	}
	for q, want := range map[string]int{`"alpha"`: 20, `"beta"`: 10, `"alpha" OR "gamma"`: 20, `"nothing"`: 0} {
		got, err := reg.DefinitionsMatching(ctx, q, ids)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != want || !slices.IsSorted(got) {
			t.Errorf("%s matches %v, want %d ids in order", q, got, want)
		}
		rows, err := db.QueryContext(ctx, `SELECT rowid FROM defs_fts WHERE defs_fts MATCH ? AND rowid IN (`+
			strings.Trim(strings.Join(strings.Fields(fmt.Sprint(ids)), ","), "[]")+`)`, q)
		if err != nil {
			t.Fatal(err)
		}
		var each []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			each = append(each, id)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, each) {
			t.Errorf("%s: %v, want what a search per id finds, %v", q, got, each)
		}
	}
	// An = after the index number is a rowid the text index was asked for.
	plan := explain(t, definitionsMatchingSQL("?,?"), `"alpha"`, 1, 2)
	if !strings.Contains(plan, "VIRTUAL TABLE INDEX") || strings.Contains(plan, "=") {
		t.Errorf("the text query runs once per id:\n%s", plan)
	}
}
