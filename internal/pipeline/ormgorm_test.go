package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tableNodes is every table node of the harness's run, by name and file.
func tableNodes(t *testing.T, h *harness) string {
	t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT s.name || ' ' || f.path FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = 'table' ORDER BY 1`, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

// TestGORMTableNameEditedInAnotherFile: AutoMigrate(&models.Company{}) gives
// no table called companies while the model's package names it otherwise, and
// adding or removing that TableName moves every use without the files that
// hold them being read again.
func TestGORMTableNameEditedInAnotherFile(t *testing.T) {
	for _, engine := range []Engine{EngineV1, EngineV2} {
		t.Run(string(engine), func(t *testing.T) { gormTableNameEdited(t, engine) })
	}
}

func gormTableNameEdited(t *testing.T, engine Engine) {
	tree := map[string]string{}
	root := filepath.Join("testdata", "ormregistry", "gorm")
	for _, p := range []string{"go.mod", "models/company.go", "models/tables.go", "models/user.go", "store/store.go", "cmd/main.go"} {
		b, err := os.ReadFile(filepath.Join(root, p))
		if err != nil {
			t.Fatal(err)
		}
		tree[p] = string(b)
	}
	h := newHarness(t, tree)
	h.resolveAll()
	if _, err := h.reg.BindTableAccesses(context.Background(), h.runID); err != nil {
		t.Fatal(err)
	}
	stated := "corp_companies models/tables.go\ncorp_users models/tables.go\norders cmd/main.go"
	if got := tableNodes(t, h); got != stated {
		t.Fatalf("tables:\n%s\nwant:\n%s", got, stated)
	}
	uses := func() string {
		var out []string
		for _, e := range h.edgeSet() {
			if strings.Contains(e, "Add") && strings.Contains(e, "table:") {
				out = append(out, e)
			}
		}
		return strings.Join(out, "\n")
	}
	if got := uses(); !strings.Contains(got, "table:corp_companies") {
		t.Fatalf("Add writes %q", got)
	}

	sync := func() {
		t.Helper()
		if _, err := Refresh(context.Background(), h.reg, h.runID, h.walker,
			RefreshOptions{RunningAs: harnessBuild, Engine: engine}); err != nil {
			t.Fatal(err)
		}
	}
	h.write("models/tables.go", "package models\n")
	sync()
	if got, want := tableNodes(t, h), "companies cmd/main.go\norders cmd/main.go\nusers cmd/main.go"; got != want {
		t.Errorf("without TableName, tables:\n%s\nwant:\n%s", got, want)
	}
	if got := uses(); !strings.Contains(got, "table:companies") {
		t.Errorf("without TableName, Add writes %q", got)
	}

	h.write("models/tables.go", tree["models/tables.go"])
	sync()
	if got := tableNodes(t, h); got != stated {
		t.Errorf("with TableName back, tables:\n%s\nwant:\n%s", got, stated)
	}

	// The migration file read again declares the default names again.
	h.write("cmd/main.go", tree["cmd/main.go"]+"\n// edited\n")
	sync()
	if got := tableNodes(t, h); got != stated {
		t.Errorf("with the migration edited, tables:\n%s\nwant:\n%s", got, stated)
	}
}
