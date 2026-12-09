package pipeline

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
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

// TestCaptureGroupOffIncremental: a file re-indexed after an edit, the
// incremental path, also drops the families index.capture leaves out.
func TestCaptureGroupOffIncremental(t *testing.T) {
	for _, tc := range []struct {
		name    string
		capture []string
		set     bool
		wantOff bool
	}{
		{"unset keeps all", nil, false, false},
		{"empty drops all", []string{}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeTree(t, root, map[string]string{"pkg/a.go": captureSrc, "web/account.ts": captureTS})
			cfg := config.Defaults()
			if tc.set {
				cfg.Capture = tc.capture
			}
			w, err := fs.NewWalker(root, cfg)
			if err != nil {
				t.Fatal(err)
			}
			// Edit both files, then re-index them one by one.
			writeTree(t, root, map[string]string{
				"pkg/a.go":       captureSrc + "\nfunc Other() {}\n",
				"web/account.ts": captureTS + "\nexport const x = 1;\n",
			})
			var fields, accesses int
			for _, p := range []string{"pkg/a.go", "web/account.ts"} {
				f, err := reindexOne(context.Background(), w, parse.NewRegistry(), p, "")
				if err != nil {
					t.Fatal(err)
				}
				fields += countFields(f)
				accesses += len(f.Analysis.Accesses)
			}
			if tc.wantOff && (fields != 0 || accesses != 0) {
				t.Errorf("capture [] after edit: fields=%d accesses=%d, want none", fields, accesses)
			}
			if !tc.wantOff && (fields == 0 || accesses == 0) {
				t.Errorf("capture unset after edit: fields=%d accesses=%d, want both", fields, accesses)
			}
		})
	}
}

// TestCaptureChangeReextractsEveryFile: index.capture changed between passes
// re-extracts every file, not only the edited ones, so the index never mixes
// files with and without a family; the run then records the new setting.
func TestCaptureChangeReextractsEveryFile(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{"pkg/a.go": captureSrc, "web/account.ts": captureTS})
	if _, all, err := h.reg.RunCapture(ctx, h.runID); err != nil || !all {
		t.Fatalf("a run indexed without the setting records every family: all=%v err=%v", all, err)
	}
	count := func(q string) int {
		var n int
		if err := h.db.QueryRowContext(ctx, q, h.runID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const fieldsQ = `SELECT count(*) FROM symbols WHERE index_run_id = ? AND kind = 'field'`
	if count(fieldsQ) == 0 {
		t.Fatal("fixture: no field symbols before the change")
	}

	cfg := config.Defaults()
	cfg.Capture = []string{}
	w, err := fs.NewWalker(h.root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.walker = w
	// One edited file, as a watcher reports it.
	h.write("pkg/a.go", captureSrc+"\nfunc Other() {}\n")
	if _, err := Incremental(ctx, h.reg, h.runID, w,
		[]FileChange{{Path: "pkg/a.go", Kind: ChangeModified}}, IncrementalOptions{Resolve: true}); err != nil {
		t.Fatal(err)
	}
	if n := count(fieldsQ); n != 0 {
		t.Errorf("%d field symbols remain after index.capture dropped fields; the unedited file kept its own", n)
	}
	kept, all, err := h.reg.RunCapture(ctx, h.runID)
	if err != nil || all || len(kept) != 0 {
		t.Errorf("RunCapture = %v, all=%v, err=%v; want the empty set recorded", kept, all, err)
	}
	// Recorded, the next pass leaves the unedited files alone.
	changed, err := captureChanged(ctx, h.reg, h.runID, w)
	if err != nil || changed {
		t.Errorf("captureChanged after the pass = %v, %v", changed, err)
	}
}
