package hookledger

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// Agents that start together open the ledger for the first time together:
// none may take the file another is creating for a damaged one.
func TestOpeningALedgerWhileAnotherCreatesIt(t *testing.T) {
	for range 40 {
		root := t.TempDir()
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := RecordEvent(context.Background(), root, Event{Time: time.Now(), Source: SourceReadSymbol, Shown: 1}); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
	}
}

// A file that stays empty is reported, after the wait and not before.
func TestAnEmptyLedgerIsReportedAfterAWait(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(Path(root)), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(root), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := OpenReadOnly(context.Background(), root); !errors.Is(err, store.ErrEmptyFile) || time.Since(start) < createWait {
		t.Errorf("after %v: %v", time.Since(start), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := OpenReadOnly(ctx, root); err == nil {
		t.Error("opened an empty ledger")
	}
}

// A ledger whose creator stopped before its schema was written, and an empty
// file, hold nothing: a reader is told there is no ledger, as in a project
// that never had one, and the next write makes it whole.
func TestALedgerWithNoSchemaReadsAsNone(t *testing.T) {
	ctx := context.Background()
	for name, make := range map[string]func(path string) error{
		"empty file": func(path string) error { return os.WriteFile(path, nil, 0o600) },
		"no schema": func(path string) error {
			db, err := store.Open(ctx, store.Options{Path: path, SingleConn: true})
			if err != nil {
				return err
			}
			return db.Close()
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Dir(Path(root)), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := make(Path(root)); err != nil {
				t.Fatal(err)
			}
			if l, err := OpenReadOnly(ctx, root); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("a reader got %v, %v; want no ledger", l, err)
			}
			// The empty file is another process's until it is a minute old.
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(Path(root), old, old); err != nil {
				t.Fatal(err)
			}
			if err := RecordEvent(ctx, root, Event{Time: time.Now(), Source: SourceReadSymbol, Raw: 9, Shown: 1}); err != nil {
				t.Fatal(err)
			}
			l, err := OpenReadOnly(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = l.Close() }()
			if got, err := l.EventsSince(ctx, time.Now().Add(-time.Hour)); err != nil || len(got) != 1 {
				t.Errorf("events %v, %v; want the one written", got, err)
			}
		})
	}
}
