package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// Recovered parser panics are reported once, by parserPanicCheck: doctor
// printed "parser resilience" twice because parseChecks reported them too.
// The issue bundle, which runs parseChecks without doctor, still reports them.
func TestDoctorReportsRecoveredPanicsOnce(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE index_runs SET recovered_panics = 2 WHERE committed = 1`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	out, _ := run(t, root, "doctor")
	if n := strings.Count(out, "parser resilience"); n != 1 {
		t.Errorf("doctor reports parser resilience %d times, want once:\n%s", n, out)
	}

	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	n := 0
	for _, c := range collectDoctorChecks(ctx, testGlobal(t, root), cmd, false) {
		if c.Name == "parser resilience" {
			n++
			if c.Status != "warn" {
				t.Errorf("the bundle's parser resilience check is %s, want warn", c.Status)
			}
		}
	}
	if n != 1 {
		t.Errorf("the bundle reports parser resilience %d times, want once", n)
	}
}
