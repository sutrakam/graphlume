package hookledger

import (
	"context"
	"errors"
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
