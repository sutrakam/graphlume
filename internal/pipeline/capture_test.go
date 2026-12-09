package pipeline

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const captureSrc = `package pkg

import "database/sql"

type Account struct {
	Balance int
}

func Save(db *sql.DB) {
	db.Exec("INSERT INTO accounts (id) VALUES (1)")
}
`

const captureTS = `export class Account {
  balance: number = 0;
  owner: string = "";
  close(): void {}
}
`

// captureFacts merges the facts of both fixture files.
func captureFacts(t *testing.T, capture []string, set bool) FileFacts {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, map[string]string{"pkg/a.go": captureSrc, "web/account.ts": captureTS})
	cfg := config.Defaults()
	if set {
		cfg.Capture = capture
	}
	w, err := fs.NewWalker(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var c collector
	if _, err := NewRunner(w, Options{}).Run(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	var out FileFacts
	for _, f := range c.facts {
		out.Symbols = append(out.Symbols, f.Symbols...)
		out.Analysis.Accesses = append(out.Analysis.Accesses, f.Analysis.Accesses...)
	}
	return out
}

func countFields(f FileFacts) int {
	n := 0
	for _, s := range f.Symbols {
		if s.Kind == model.KindField {
			n++
		}
	}
	return n
}

// TestCaptureGroupOff: with a family left out of index.capture, no rows of
// that family are produced; with it listed (or the key unset) they are.
func TestCaptureGroupOff(t *testing.T) {
	all := captureFacts(t, nil, false)
	if countFields(all) == 0 || len(all.Analysis.Accesses) == 0 {
		t.Fatalf("default run: fields=%d accesses=%d, want both present (fixture is wrong)", countFields(all), len(all.Analysis.Accesses))
	}
	off := captureFacts(t, []string{}, true)
	if n := countFields(off); n != 0 {
		t.Errorf("fields off: %d field symbols remain", n)
	}
	if n := len(off.Analysis.Accesses); n != 0 {
		t.Errorf("io off: %d table accesses remain", n)
	}
	onlyIO := captureFacts(t, []string{config.CaptureIO}, true)
	if countFields(onlyIO) != 0 || len(onlyIO.Analysis.Accesses) == 0 {
		t.Errorf("capture [io]: fields=%d accesses=%d", countFields(onlyIO), len(onlyIO.Analysis.Accesses))
	}
}
