package pipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestADataDumpIsRecordedWithItsReasonAndTheSetting: the row names data_dump
// and the setting that would index it, so status and the portal can say why.
func TestADataDumpIsRecordedWithItsReasonAndTheSetting(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"db/export.sql": strings.Repeat("INSERT INTO payments VALUES (1, 'a');\n", 40),
		"pkg/a.go":      "package pkg\n\nfunc A() {}\n",
	})
	w, err := fs.NewWalker(root, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	var c collector
	if _, err := NewRunner(w, Options{}).Run(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	for _, f := range c.facts {
		if f.File.Path != "db/export.sql" {
			continue
		}
		if f.File.ParseStatus != model.ParseStatusSkipped || f.File.ParseReason() != model.ParseReasonDataDump {
			t.Fatalf("export.sql: status=%q reason=%q, want skipped / data_dump", f.File.ParseStatus, f.File.ParseReason())
		}
		if !strings.Contains(f.File.ParseError, "index.include_data_dumps") {
			t.Errorf("stored reason %q does not name the setting", f.File.ParseError)
		}
		return
	}
	t.Fatal("db/export.sql was not recorded")
}
