package registry

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// TestEveryLineColumnMovesWithAComment: ApplyCommentEdit moves the rows of the
// tables it knows. A table with a line column that is neither moved nor named
// here with the reason would keep lines of a text that is gone.
func TestEveryLineColumnMovesWithAComment(t *testing.T) {
	r, _ := newTestRegistry(t)
	still := map[string]string{
		"infra_units":    "a deployment manifest's; no Go file is one",
		"infra_ports":    "a deployment manifest's; no Go file is one",
		"infra_keys":     "a deployment manifest's; no Go file is one",
		"infra_env_from": "a deployment manifest's; no Go file is one",
		"infra_problems": "a deployment manifest's; no Go file is one",
		"generated_from": "pipeline/commentedit.go replaces a file with a generated-code header",
		"proof_staging":  "empty between imports",
	}
	moved := map[string][]string{}
	for _, lt := range linedTables {
		moved[lt.name] = append([]string{lt.key}, lt.others...)
	}
	rows, err := r.db.QueryContext(context.Background(), `
		SELECT m.name, c.name FROM sqlite_master m, pragma_table_info(m.name) c
		 WHERE m.type = 'table' AND (c.name = 'line' OR c.name LIKE '%\_line' ESCAPE '\')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table, col string
		if err := rows.Scan(&table, &col); err != nil {
			t.Fatal(err)
		}
		if _, ok := still[table]; !ok && !slices.Contains(moved[table], col) {
			t.Errorf("%s.%s holds a line and ApplyCommentEdit leaves it: add it to linedTables, or to this list with a reason", table, col)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestLineShifts(t *testing.T) {
	got := shiftsOf(map[int]int{1: 1, 3: 3, 4: 6, 5: 7, 9: 8})
	if want := []lineShift{{4, 2}, {9, -1}}; !slices.Equal(got, want) {
		t.Fatalf("shifts %v, want %v", got, want)
	}
	if sql := moved("n", got); strings.Index(sql, "n >= 9") > strings.Index(sql, "n >= 4") {
		t.Errorf("the later line must be tried first: %s", sql)
	}
	if got := shiftsOf(map[int]int{1: 1, 2: 2}); got != nil {
		t.Errorf("nothing moved, got %v", got)
	}
}
